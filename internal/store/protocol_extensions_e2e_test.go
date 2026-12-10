package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func extensionCode(t *testing.T, err error, code protocol.ErrorCode) {
	t.Helper()
	var coded *protocol.Error
	if !errors.As(err, &coded) || coded.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

const inventoryExtensionConfig = `[[extensions.inventory]]
version = 1

[extensions.inventory.fields.serial]
kind = "string"
required = true
indexed = true
unique = true

[extensions.inventory.fields.count]
kind = "integer"
indexed = true

[extensions.inventory.fields.parent]
kind = "reference"
indexed = true

[extensions.inventory.fields.active]
kind = "boolean"

[[extensions.audit]]
version = 1

[extensions.audit.fields.serial]
kind = "string"
indexed = true
`

const relationsExtensionConfig = `[[extensions.relations]]
version = 1

[extensions.relations.fields.parent]
kind = "reference"
required = true
indexed = true
`

func TestPublicExtensionsLifecycle(t *testing.T) {
	_, api, _ := newProtocolFixtureWithConfig(t, inventoryExtensionConfig)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	parent,err:=api.Create(ctx,"parent",protocol.ObservationCreateInput{ProjectID:"stock",Type:"note",Title:"Warehouse",Content:"Warehouse record"})
	if err!=nil { t.Fatal(err) }
	refJSON,err:=json.Marshal(parent)
	if err!=nil { t.Fatal(err) }
	ext:=protocol.Extensions{
		"inventory":{Version:1,Fields:map[string]json.RawMessage{
			"serial":json.RawMessage(`"ABC"`),"count":json.RawMessage("9007199254740993"),"parent":refJSON,"active":json.RawMessage("true"),
		}},
		"audit":{Version:1,Fields:map[string]json.RawMessage{"serial":json.RawMessage(`"verified"`)}},
	}
	input:=protocol.ObservationCreateInput{ProjectID:"stock",Type:"asset",Title:"Inventory item",Content:"Stored equipment",Extensions:ext}
	ref,err:=api.Create(ctx,"asset",input)
	if err!=nil { t.Fatal(err) }
	retry,err:=api.Create(ctx,"asset",input)
	if err!=nil||retry!=ref { t.Fatalf("idempotent create: %v %v",retry,err) }
	obs,err:=api.Get(ctx,ref)
	if err!=nil||obs.Content!=input.Content||!reflect.DeepEqual(obs.Extensions,ext) { t.Fatalf("get: %+v %v",obs,err) }
	_,err=api.Create(ctx,"duplicate-serial",input)
	extensionCode(t,err,protocol.CodeConflict)
	bad:=input
	bad.Extensions=protocol.Extensions{"inventory":{Version:1,Fields:map[string]json.RawMessage{"count":json.RawMessage("2")}}}
	_,err=api.Create(ctx,"missing-required",bad)
	extensionCode(t,err,protocol.CodeInvalidRequest)
	bad.Extensions=protocol.Extensions{"inventory":{Version:1,Fields:map[string]json.RawMessage{"serial":json.RawMessage("12")}}}
	_,err=api.Create(ctx,"wrong-type",bad)
	extensionCode(t,err,protocol.CodeInvalidRequest)
	bad.Extensions=protocol.Extensions{"unregistered":{Version:1,Fields:map[string]json.RawMessage{"serial":json.RawMessage(`"XYZ"`)}}}
	_,err=api.Create(ctx,"unregistered",bad)
	extensionCode(t,err,protocol.CodeInvalidRequest)
	bad.Extensions=protocol.Extensions{"inventory":{Version:1,Fields:map[string]json.RawMessage{"serial":json.RawMessage(`"XYZ"`),"parent":refJSON}}}
	bad.ProjectID="different-project"
	_,err=api.Create(ctx,"cross-project",bad)
	extensionCode(t,err,protocol.CodeProjectMismatch)

	// A newer observation with matching text must not hide an older indexed match.
	_,err=api.Create(ctx,"unrelated",protocol.ObservationCreateInput{ProjectID:"stock",Type:"asset",Title:"New item",Content:"Stored equipment",Extensions:protocol.Extensions{"inventory":{Version:1,Fields:map[string]json.RawMessage{"serial":json.RawMessage(`"OTHER"`)}}}})
	if err!=nil { t.Fatal(err) }
	for _,query:=range []string{"","equipment"} {
		matches,err:=api.Search(ctx,protocol.ObservationSearchInput{ProjectID:"stock",Query:query,Limit:1,ExtensionFilters:[]protocol.ExtensionFilter{
			{Namespace:"inventory",Version:1,Field:"count",Value:json.RawMessage("9007199254740993")},
			{Namespace:"inventory",Version:1,Field:"parent",Value:refJSON},
			{Namespace:"audit",Version:1,Field:"serial",Value:json.RawMessage(`"verified"`)},
		}})
		if err!=nil||len(matches)!=1||matches[0].Observation.Ref!=ref||!reflect.DeepEqual(matches[0].Observation.Extensions,ext) {
			t.Fatalf("indexed query %q: %+v %v",query,matches,err)
		}
	}
	_,err=api.Search(ctx,protocol.ObservationSearchInput{ProjectID:"stock",ExtensionFilters:[]protocol.ExtensionFilter{{Namespace:"inventory",Version:1,Field:"active",Value:json.RawMessage("true")}}})
	extensionCode(t,err,protocol.CodeInvalidRequest)
	timeline,err:=api.Timeline(ctx,protocol.ObservationTimelineInput{Ref:ref,Before:3,After:3})
	if err!=nil||!reflect.DeepEqual(timeline.Focus.Extensions,ext) { t.Fatalf("timeline: %+v %v",timeline,err) }

	rev:=obs.RevisionCount
	title:="Claimed item"
	updated,err:=api.Update(ctx,"claim",protocol.ObservationUpdateInput{Ref:ref,ExpectedRevision:&rev,Changes:protocol.ObservationChanges{Title:&title}})
	if err!=nil||updated.RevisionCount!=rev+1||!reflect.DeepEqual(updated.Extensions,ext) { t.Fatalf("conditional update: %+v %v",updated,err) }
	replayed,err:=api.Update(ctx,"claim",protocol.ObservationUpdateInput{Ref:ref,ExpectedRevision:&rev,Changes:protocol.ObservationChanges{Title:&title}})
	if err!=nil||replayed.RevisionCount!=updated.RevisionCount { t.Fatalf("replayed update: %+v %v",replayed,err) }
	_,err=api.Update(ctx,"stale-claim",protocol.ObservationUpdateInput{Ref:ref,ExpectedRevision:&rev,Changes:protocol.ObservationChanges{Title:&title}})
	extensionCode(t,err,protocol.CodeConflict)
	// Invalid metadata and a content change must roll back together.
	badFields:=protocol.Extensions{"inventory":{Version:1,Fields:map[string]json.RawMessage{"serial":json.RawMessage(`"OTHER"`)}}}
	content:="Must not persist"
	_,err=api.Update(ctx,"invalid-atomic-update",protocol.ObservationUpdateInput{Ref:ref,Changes:protocol.ObservationChanges{Content:&content,Extensions:&badFields}})
	extensionCode(t,err,protocol.CodeConflict)
	unchanged,err:=api.Get(ctx,ref)
	if err!=nil||unchanged.Content!=input.Content||unchanged.RevisionCount!=updated.RevisionCount { t.Fatalf("partial update: %+v %v",unchanged,err) }

	schemas,err:=api.ListExtensionSchemas(ctx)
	if err!=nil||len(schemas)!=2 { t.Fatalf("schemas: %+v %v",schemas,err) }
	empty:=protocol.Extensions{}
	cleared,err:=api.Update(ctx,"clear",protocol.ObservationUpdateInput{Ref:ref,Changes:protocol.ObservationChanges{Extensions:&empty}})
	if err!=nil||len(cleared.Extensions)!=0 { t.Fatalf("clear: %+v %v",cleared,err) }
}

func TestPublicExtensionsArchiveAndNativeReferences(t *testing.T) {
	_, source, _ := newProtocolFixtureWithConfig(t, relationsExtensionConfig)
	_, destination, _ := newProtocolFixtureWithConfig(t, relationsExtensionConfig)
	_, unconfigured, _ := newProtocolFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	schema:=protocol.ExtensionSchema{Namespace:"relations",Version:1,Fields:map[string]protocol.ExtensionField{"parent":{Kind:protocol.FieldReference,Required:true,Indexed:true}}}
	parent,err:=source.Create(ctx,"parent",protocol.ObservationCreateInput{ProjectID:"archive",Type:"note",Title:"Parent",Content:"Parent memory"})
	if err!=nil { t.Fatal(err) }
	raw,err:=json.Marshal(parent)
	if err!=nil { t.Fatal(err) }
	ext:=protocol.Extensions{"relations":{Version:1,Fields:map[string]json.RawMessage{"parent":raw}}}
	child,err:=source.Create(ctx,"child",protocol.ObservationCreateInput{ProjectID:"archive",Type:"note",Title:"Child",Content:"Child memory",Extensions:ext})
	if err!=nil { t.Fatal(err) }
	if err:=source.Delete(ctx,"delete-parent",parent);err!=nil { t.Fatal(err) }
	archive,err:=source.Export(ctx)
	if err!=nil||len(archive.ExtensionSchemas)!=1||len(archive.Observations)!=2 { t.Fatalf("archive: %+v %v",archive,err) }
	// Force a forward reference in the archive and preserve the tombstone.
	if archive.Observations[0].Ref==parent { archive.Observations[0],archive.Observations[1]=archive.Observations[1],archive.Observations[0] }
	_, err = unconfigured.Import(ctx, "missing-config", protocol.ArchiveImportInput{Archive:archive})
	extensionCode(t, err, protocol.CodeInvalidRequest)
	registered, err := unconfigured.ListExtensionSchemas(ctx)
	if err != nil || len(registered) != 0 { t.Fatalf("import registered undeclared schemas: %+v %v", registered, err) }
	result,err:=destination.Import(ctx,"import",protocol.ArchiveImportInput{Archive:archive})
	if err!=nil||result.ObservationsImported!=2 { t.Fatalf("import: %+v %v",result,err) }
	recovered,err:=destination.Get(ctx,child)
	if err!=nil||!reflect.DeepEqual(recovered.Extensions,ext) { t.Fatalf("reference lost: %+v %v",recovered,err) }
	_,err=destination.Get(ctx,parent)
	extensionCode(t,err,protocol.CodeNotFound)
	if _,err:=destination.Import(ctx,"import-again",protocol.ArchiveImportInput{Archive:archive});err!=nil { t.Fatal(err) }
	matches,err:=destination.Search(ctx,protocol.ObservationSearchInput{ProjectID:"archive",ExtensionFilters:[]protocol.ExtensionFilter{{Namespace:"relations",Version:1,Field:"parent",Value:raw}}})
	if err!=nil||len(matches)!=1||matches[0].Observation.Ref!=child { t.Fatalf("imported index: %+v %v",matches,err) }
	conflict:=schema
	conflict.Fields=map[string]protocol.ExtensionField{"parent":{Kind:protocol.FieldString,Required:true,Indexed:true}}
	archive.ExtensionSchemas=[]protocol.ExtensionSchema{conflict}
	_,err=destination.Import(ctx,"conflicting-archive",protocol.ArchiveImportInput{Archive:archive})
	extensionCode(t,err,protocol.CodeConflict)
}

func TestPublicExtensionFiltersAcrossVersions(t *testing.T) {
	const definitions = `[[extensions.records]]
version = 1
[extensions.records.fields.status]
kind = "string"
indexed = true
[extensions.records.fields.parent]
kind = "reference"
indexed = true
[extensions.records.fields.private_note]
kind = "string"
[[extensions.records]]
version = 2
[extensions.records.fields.status]
kind = "string"
indexed = true
[extensions.records.fields.parent]
kind = "reference"
indexed = true
[extensions.records.fields.private_note]
kind = "string"
[extensions.records.fields.priority]
kind = "integer"
indexed = true
`
	_, api, _ := newProtocolFixtureWithConfig(t, definitions)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	parent, err := api.Create(ctx, "parent-record", protocol.ObservationCreateInput{
		ProjectID: "records", Type: "note", Title: "Parent", Content: "Parent record",
	})
	if err != nil {
		t.Fatal(err)
	}
	rawParent, err := json.Marshal(parent)
	if err != nil {
		t.Fatal(err)
	}
	create := func(id string, version int64, status string, priority bool) protocol.ResourceRef {
		t.Helper()
		fields := map[string]json.RawMessage{
			"status": json.RawMessage(status), "parent": rawParent,
			"private_note": json.RawMessage(`"internal"`),
		}
		if priority {
			fields["priority"] = json.RawMessage("9007199254740993")
		}
		ref, err := api.Create(ctx, id, protocol.ObservationCreateInput{
			ProjectID: "records", Type: "asset", Title: id, Content: "Searchable inventory record",
			Extensions: protocol.Extensions{"records": {Version: version, Fields: fields}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	first := create("first-record", 1, `"open"`, false)
	second := create("second-record", 2, `"open"`, true)
	create("closed-record", 2, `"closed"`, false)

	status := protocol.ExtensionFilter{Namespace: "records", Field: "status", Value: json.RawMessage(`"open"`)}
	priority := protocol.ExtensionFilter{Namespace: "records", Field: "priority", Value: json.RawMessage("9007199254740993")}
	parentFilter := protocol.ExtensionFilter{Namespace: "records", Field: "parent", Value: rawParent}
	check := func(query string, filters []protocol.ExtensionFilter, want ...protocol.ResourceRef) {
		t.Helper()
		matches, err := api.Search(ctx, protocol.ObservationSearchInput{
			ProjectID: "records", Query: query, ExtensionFilters: filters,
		})
		if err != nil || len(matches) != len(want) {
			t.Fatalf("query %q: %+v %v", query, matches, err)
		}
		expected := make(map[protocol.ResourceRef]bool, len(want))
		for _, ref := range want {
			expected[ref] = true
		}
		for _, match := range matches {
			if !expected[match.Observation.Ref] {
				t.Fatalf("unexpected or duplicate reference: %v", match.Observation.Ref)
			}
			delete(expected, match.Observation.Ref)
		}
	}
	for _, query := range []string{"", "inventory"} {
		check(query, []protocol.ExtensionFilter{status}, first, second)
		exact := status
		exact.Version = 1
		check(query, []protocol.ExtensionFilter{exact}, first)
		exact.Version = 2
		check(query, []protocol.ExtensionFilter{exact}, second)
		check(query, []protocol.ExtensionFilter{priority}, second)
		check(query, []protocol.ExtensionFilter{status, priority, parentFilter}, second)
	}
	for _, invalid := range []protocol.ExtensionFilter{
		{Namespace: "records", Field: "private_note", Value: json.RawMessage(`"internal"`)},
		{Namespace: "records", Field: "missing", Value: json.RawMessage("true")},
		{Namespace: "records", Field: "priority", Value: json.RawMessage(`"2"`)},
		{Namespace: "records", Version: 1, Field: "priority", Value: json.RawMessage("2")},
		{Namespace: "records", Version: -1, Field: "status", Value: json.RawMessage(`"open"`)},
		{Namespace: "records", Version: 3, Field: "status", Value: json.RawMessage(`"open"`)},
	} {
		_, err := api.Search(ctx, protocol.ObservationSearchInput{ProjectID: "records", ExtensionFilters: []protocol.ExtensionFilter{invalid}})
		extensionCode(t, err, protocol.CodeInvalidRequest)
	}
	_, err = api.Search(ctx, protocol.ObservationSearchInput{ExtensionFilters: []protocol.ExtensionFilter{parentFilter}})
	extensionCode(t, err, protocol.CodeInvalidRequest)
	_, err = api.Search(ctx, protocol.ObservationSearchInput{ProjectID: "other", ExtensionFilters: []protocol.ExtensionFilter{parentFilter}})
	extensionCode(t, err, protocol.CodeProjectMismatch)
}
