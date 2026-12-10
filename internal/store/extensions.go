package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// InstallExtensionSchemas applies the startup configuration atomically.
// Historical definitions are retained for existing observations and archives.
// No public RPC can register a schema from an arbitrary configuration file.
func (s *Store) InstallExtensionSchemas(ctx context.Context, schemas []protocol.ExtensionSchema) error {
	if len(schemas) == 0 {
		return nil
	}
	return s.withTx(func(tx *sql.Tx) error {
		q := s.q.WithTx(tx)
		pending, err := pendingExtensionSchemas(ctx, q, schemas)
		if err != nil {
			return err
		}
		for _, schema := range pending {
			raw, err := json.Marshal(schema)
			if err != nil {
				return err
			}
			if err := q.InsertExtensionSchema(ctx, dbgen.InsertExtensionSchemaParams{
				Namespace: schema.Namespace, Version: schema.Version, Definition: string(raw),
			}); err != nil {
				return fmt.Errorf("extension %s version %d: %w", schema.Namespace, schema.Version, err)
			}
		}
		return nil
	})
}

func extensionConflict(message string)error{
	return &protocol.Error{Code:protocol.CodeConflict,Message:message}
}

func listExtensionSchemas(ctx context.Context,q *dbgen.Queries)([]protocol.ExtensionSchema,error){
	rows,err:=q.ListExtensionSchemas(ctx)
	if err!=nil { return nil,err }
	result:=make([]protocol.ExtensionSchema,0,len(rows))
	for _,row:=range rows {
		var schema protocol.ExtensionSchema
		if err:=json.Unmarshal([]byte(row.Definition),&schema);err!=nil { return nil,err }
		if schema.Namespace!=row.Namespace||schema.Version!=row.Version { return nil,fmt.Errorf("stored extension schema identity mismatch") }
		if err:=schema.Validate();err!=nil { return nil,err }
		result=append(result,schema)
	}
	return result,nil
}

func getExtensionSchema(ctx context.Context,q *dbgen.Queries,namespace string,version int64)(protocol.ExtensionSchema,error){
	var schema protocol.ExtensionSchema
	raw,err:=q.GetExtensionSchema(ctx,dbgen.GetExtensionSchemaParams{Namespace:namespace,Version:version})
	if err==sql.ErrNoRows { return schema,&protocol.Error{Code:protocol.CodeInvalidRequest,Message:"extension schema is not registered"} }
	if err!=nil { return schema,err }
	if err:=json.Unmarshal([]byte(raw),&schema);err!=nil { return schema,err }
	if schema.Namespace!=namespace||schema.Version!=version { return schema,fmt.Errorf("stored extension schema identity mismatch") }
	return schema,schema.Validate()
}

// ValidateExtensionSchemas checks startup compatibility without installing
// anything. The installation transaction repeats this check before writing.
func (s *Store) ValidateExtensionSchemas(ctx context.Context, schemas []protocol.ExtensionSchema) error {
	_, err := pendingExtensionSchemas(ctx, s.q, schemas)
	return err
}

// pendingExtensionSchemas validates the complete candidate against immutable
// registered definitions and earlier versions in the same candidate. It never writes.
func pendingExtensionSchemas(ctx context.Context, q *dbgen.Queries, schemas []protocol.ExtensionSchema) ([]protocol.ExtensionSchema, error) {
	if len(schemas) == 0 {
		return nil, nil
	}
	all, err := listExtensionSchemas(ctx, q)
	if err != nil {
		return nil, err
	}
	ordered := append([]protocol.ExtensionSchema(nil), schemas...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Namespace != ordered[j].Namespace {
			return ordered[i].Namespace < ordered[j].Namespace
		}
		return ordered[i].Version < ordered[j].Version
	})
	pending := make([]protocol.ExtensionSchema, 0, len(ordered))
	for i, schema := range ordered {
		if i > 0 && ordered[i-1].Namespace == schema.Namespace && ordered[i-1].Version == schema.Version {
			return nil, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: fmt.Sprintf("duplicate extension %s version %d", schema.Namespace, schema.Version)}
		}
		insert, err := extensionRegistrationRequired(schema, all)
		if err != nil {
			return nil, fmt.Errorf("extension %s version %d: %w", schema.Namespace, schema.Version, err)
		}
		if insert {
			pending = append(pending, schema)
			all = append(all, schema)
		}
	}
	return pending, nil
}

func extensionRegistrationRequired(schema protocol.ExtensionSchema, all []protocol.ExtensionSchema) (bool, error) {
	if err := schema.Validate(); err != nil { return false, err }
	raw, err := json.Marshal(schema)
	if err != nil { return false, err }
	var previous *protocol.ExtensionSchema
	for _, existing := range all {
		if existing.Namespace != schema.Namespace { continue }
		if existing.Version == schema.Version {
			prior, err := json.Marshal(existing)
			if err != nil { return false, err }
			if string(raw) != string(prior) { return false, extensionConflict("extension schema version is immutable") }
			return false, nil
		}
		if existing.Version < schema.Version && (previous == nil || existing.Version > previous.Version) {
			v := existing
			previous = &v
		}
	}
	if previous == nil {
		if schema.Version != 1 { return false, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "first extension schema version must be 1"} }
	} else if err := schema.ValidateSuccessor(*previous); err != nil { return false, err }
	return true, nil
}

// References are stored by the native observation sync identity. The
// project is derived from the source observation's current session, so
// project identity migration does not leave embedded stale project URIs.
func storedExtensionValue(ctx context.Context,q *dbgen.Queries,project string,field protocol.ExtensionField,raw json.RawMessage,archive bool)(string,error){
	if field.Kind!=protocol.FieldReference { return string(raw),nil }
	var ref protocol.ResourceRef
	if err:=json.Unmarshal(raw,&ref);err!=nil { return "",err }
	if ref.ProjectID!=project {
		return "",&protocol.Error{Code:protocol.CodeProjectMismatch,Message:"extension references must belong to the same project"}
	}
	if archive {
		target,err:=q.GetObservationBySyncIDIncludingDeleted(ctx,sqlNullString(ref.SyncID))
		if err==sql.ErrNoRows { return "",&protocol.Error{Code:protocol.CodeNotFound,Message:"extension reference not found"} }
		if err!=nil { return "",err }
		if target.Project!=project { return "",&protocol.Error{Code:protocol.CodeProjectMismatch,Message:"extension reference project mismatch"} }
	} else {
		target,err:=q.GetLiveObservationBySyncID(ctx,sqlNullString(ref.SyncID))
		if err==sql.ErrNoRows { return "",&protocol.Error{Code:protocol.CodeNotFound,Message:"extension reference not found"} }
		if err!=nil { return "",err }
		if target.Project!=project { return "",&protocol.Error{Code:protocol.CodeProjectMismatch,Message:"extension reference project mismatch"} }
	}
	encoded,err:=json.Marshal(ref.SyncID)
	return string(encoded),err
}

func replaceExtensions(ctx context.Context,q *dbgen.Queries,id int64,project string,extensions protocol.Extensions,archive bool)error{
	var fields []dbgen.InsertObservationExtensionFieldParams
	namespaces:=make([]string,0,len(extensions))
	for name:=range extensions { namespaces=append(namespaces,name) }
	sort.Strings(namespaces)
	for _,namespace:=range namespaces {
		extension:=extensions[namespace]
		schema,err:=getExtensionSchema(ctx,q,namespace,extension.Version)
		if err!=nil { return err }
		normalized,err:=schema.Normalize(extension)
		if err!=nil { return err }
		names:=make([]string,0,len(normalized.Fields))
		for name:=range normalized.Fields { names=append(names,name) }
		sort.Strings(names)
		for _,name:=range names {
			field:=schema.Fields[name]
			value,err:=storedExtensionValue(ctx,q,project,field,normalized.Fields[name],archive)
			if err!=nil { return err }
			if field.Unique {
				owner,err:=q.FindUniqueExtensionField(ctx,dbgen.FindUniqueExtensionFieldParams{Namespace:namespace,FieldName:name,FieldValue:value})
				if err!=nil&&err!=sql.ErrNoRows { return err }
				if err==nil&&owner!=id { return &protocol.Error{Code: protocol.CodeConflict, Reason: protocol.ConflictIdentityExists, Message: "extension field value is already assigned: "+namespace+"."+name} }
			}
			fields=append(fields,dbgen.InsertObservationExtensionFieldParams{
				ObservationID:id,Namespace:namespace,Version:extension.Version,FieldName:name,FieldValue:value,
				IsIndexed:boolToInt64(field.Indexed),IsUnique:boolToInt64(field.Unique),
			})
		}
	}
	if err:=q.DeleteObservationExtensionFields(ctx,id);err!=nil { return err }
	for _,field:=range fields {
		if err:=q.InsertObservationExtensionField(ctx,field);err!=nil { return err }
	}
	return nil
}

func readExtensions(ctx context.Context,q *dbgen.Queries,id int64,project string)(protocol.Extensions,error){
	rows,err:=q.ListObservationExtensionFields(ctx,id)
	if err!=nil||len(rows)==0 { return nil,err }
	result:=make(protocol.Extensions)
	schemas:=make(map[string]protocol.ExtensionSchema)
	for _,row:=range rows {
		schema,ok:=schemas[row.Namespace]
		if !ok {
			schema,err=getExtensionSchema(ctx,q,row.Namespace,row.Version)
			if err!=nil { return nil,err }
			schemas[row.Namespace]=schema
		}
		field,ok:=schema.Fields[row.FieldName]
		if !ok||schema.Version!=row.Version||row.IsIndexed!=boolToInt64(field.Indexed)||row.IsUnique!=boolToInt64(field.Unique) {
			return nil,fmt.Errorf("stored extension field does not match schema")
		}
		raw:=json.RawMessage(row.FieldValue)
		if field.Kind==protocol.FieldReference {
			var syncID string
			if err:=json.Unmarshal(raw,&syncID);err!=nil { return nil,err }
			ref,err:=protocol.NewObservationRef(project,syncID)
			if err!=nil { return nil,err }
			raw,err=json.Marshal(ref)
			if err!=nil { return nil,err }
		}
		ext,ok:=result[row.Namespace]
		if !ok { ext=protocol.Extension{Version:row.Version,Fields:make(map[string]json.RawMessage)} }
		ext.Fields[row.FieldName]=raw
		result[row.Namespace]=ext
	}
	for namespace,ext:=range result {
		normalized,err:=schemas[namespace].Normalize(ext)
		if err!=nil { return nil,err }
		result[namespace]=normalized
	}
	return result,nil
}

type storedExtensionFilter struct {
	Namespace string  `json:"namespace"`
	Versions  []int64 `json:"versions"`
	Field     string  `json:"field"`
	Kind protocol.FieldKind `json:"kind"`
	Values []string `json:"values"`
	Comparisons []int `json:"comparisons"`
}

// resolveExtensionFilter selects compatible registered definitions without
// changing historical observations. Missing fields are excluded, not coerced.
func resolveExtensionFilter(schemas []protocol.ExtensionSchema, filter protocol.ExtensionFilter) ([]int64, protocol.ExtensionField, error) {
	var versions []int64
	var definition protocol.ExtensionField
	if filter.Version < 0 {
		return nil, definition, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "extension filter version must be nonnegative"}
	}
	for _, schema := range schemas {
		if schema.Namespace != filter.Namespace || (filter.Version != 0 && schema.Version != filter.Version) {
			continue
		}
		field, ok := schema.Fields[filter.Field]
		if !ok {
			continue
		}
		if !field.Indexed {
			return nil, definition, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "extension filter field is not indexed"}
		}
		if len(versions) != 0 && field != definition {
			return nil, definition, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "incompatible extension filter field definitions"}
		}
		definition = field
		versions = append(versions, schema.Version)
	}
	if len(versions) == 0 {
		return nil, definition, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "extension filter requires a registered indexed field"}
	}
	return versions, definition, nil
}

func extensionFilterJSON(ctx context.Context, q *dbgen.Queries, opts SearchOptions) (string, error) {
	filters := make([]storedExtensionFilter, 0, len(opts.ExtensionFilters))
	if len(opts.ExtensionFilters) != 0 {
		schemas, err := listExtensionSchemas(ctx, q)
		if err != nil {
			return "", err
		}
		for _, filter := range opts.ExtensionFilters {
			versions, field, err := resolveExtensionFilter(schemas, filter)
			if err != nil {
				return "", err
			}
			resolved, err := normalizeStoredExtensionFilter(ctx, q, opts.Project, filter, versions, field)
			if err != nil {
				return "", err
			}
			filters = append(filters, resolved)
		}
	}
	data, err := json.Marshal(filters)
	return string(data), err
}

func normalizeStoredExtensionFilter(ctx context.Context, q *dbgen.Queries, project string, filter protocol.ExtensionFilter, versions []int64, field protocol.ExtensionField) (storedExtensionFilter, error) {
	out := storedExtensionFilter{
		Namespace: filter.Namespace, Versions: versions, Field: filter.Field, Kind: field.Kind,
		Values: make([]string, 0), Comparisons: make([]int, 0),
	}
	invalid := func(message string) (storedExtensionFilter, error) {
		return out, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: message}
	}
	var rawValues []json.RawMessage
	switch filter.Operator {
	case protocol.FilterIn:
		if len(filter.Value) != 0 || len(filter.Values) == 0 || len(filter.Values) > 100 {
			return invalid("in requires 1 to 100 values and no value")
		}
		rawValues = filter.Values
	case "", protocol.FilterEqual, protocol.FilterGreater, protocol.FilterGreaterEqual, protocol.FilterLess, protocol.FilterLessEqual:
		if len(filter.Value) == 0 || len(filter.Values) != 0 {
			return invalid("operator requires exactly one value")
		}
		rawValues = []json.RawMessage{filter.Value}
		switch filter.Operator {
		case protocol.FilterGreater:
			out.Comparisons = []int{1}
		case protocol.FilterGreaterEqual:
			out.Comparisons = []int{0, 1}
		case protocol.FilterLess:
			out.Comparisons = []int{-1}
		case protocol.FilterLessEqual:
			out.Comparisons = []int{-1, 0}
		}
	default:
		return invalid("unsupported extension filter operator")
	}
	if len(out.Comparisons) != 0 && field.Kind != protocol.FieldInteger && field.Kind != protocol.FieldNumber && field.Kind != protocol.FieldString {
		return invalid("ordered comparisons require an integer, number or string field")
	}
	if field.Kind == protocol.FieldReference && project == "" {
		return invalid("reference filters require an explicit project")
	}
	for _, raw := range rawValues {
		normalized, err := field.Normalize(raw)
		if err != nil {
			return out, err
		}
		value, err := storedExtensionValue(ctx, q, project, field, normalized, true)
		if err != nil {
			return out, err
		}
		out.Values = append(out.Values, value)
	}
	sort.Strings(out.Values)
	return out, nil
}
