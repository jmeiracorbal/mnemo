package protocol

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestExtensionSchemaValidationAndEvolution(t *testing.T) {
	s:=ExtensionSchema{Namespace:"inventory",Version:1,Fields:map[string]ExtensionField{
		"serial":{Kind:FieldString,Required:true,Indexed:true,Unique:true},
		"owner":{Kind:FieldReference,Indexed:true},
		"quantity":{Kind:FieldInteger},
	}}
	if err:=s.Validate();err!=nil { t.Fatal(err) }
	next:=ExtensionSchema{Namespace:s.Namespace,Version:2,Fields:map[string]ExtensionField{}}
	for k,v:=range s.Fields { next.Fields[k]=v }
	next.Fields["active"]=ExtensionField{Kind:FieldBoolean,Indexed:true}
	if err:=next.ValidateSuccessor(s);err!=nil { t.Fatal(err) }
	next.Fields["quantity"]=ExtensionField{Kind:FieldNumber}
	if err:=next.ValidateSuccessor(s);err==nil { t.Fatal("incompatible redefinition accepted") }
	next.Fields["quantity"]=s.Fields["quantity"]
	next.Fields["active"]=ExtensionField{Kind:FieldBoolean,Required:true}
	if err:=next.ValidateSuccessor(s);err==nil { t.Fatal("required addition accepted") }
}

func TestExtensionScalarTypesAndCanonicalValues(t *testing.T) {
	for _,test:=range []struct{kind FieldKind;input,want string}{
		{FieldString,`"x"`,`"x"`},
		{FieldInteger,`9223372036854775807`,`9223372036854775807`},
		{FieldNumber,`1.00`,`1`},
		{FieldNumber,`-0`,`0`},
		{FieldBoolean,`true`,`true`},
		{FieldReference,`"mnemo://project/observations/obs-1"`,`"mnemo://project/observations/obs-1"`},
	} {
		got,err:=(ExtensionField{Kind:test.kind}).Normalize(json.RawMessage(test.input))
		if err!=nil||string(got)!=test.want { t.Fatalf("%s %s => %s, %v",test.kind,test.input,got,err) }
	}
	for _,test:=range []struct{kind FieldKind;input string}{
		{FieldInteger,`"1"`},{FieldInteger,`1.5`},{FieldInteger,`9223372036854775808`},
		{FieldNumber,`"1"`},{FieldBoolean,`0`},{FieldString,`null`},
		{FieldString,`{}`},{FieldReference,`"file:///tmp/work"`},
	} {
		if _,err:=(ExtensionField{Kind:test.kind}).Normalize(json.RawMessage(test.input));err==nil {
			t.Fatalf("invalid scalar accepted: %s %s",test.kind,test.input)
		}
	}
}

func TestExtensionRequiredFields(t *testing.T) {
	s:=ExtensionSchema{Namespace:"inventory",Version:1,Fields:map[string]ExtensionField{
		"serial":{Kind:FieldString,Required:true,Indexed:true,Unique:true},
		"quantity":{Kind:FieldInteger},
	}}
	e:=Extension{Version:1,Fields:map[string]json.RawMessage{"quantity":json.RawMessage("2")}}
	if _,err:=s.Normalize(e);err==nil { t.Fatal("missing required field accepted") }
	e.Fields["serial"]=json.RawMessage(`"ABC"`)
	if _,err:=s.Normalize(e);err!=nil { t.Fatal(err) }
	e.Fields["unregistered"]=json.RawMessage("true")
	if _,err:=s.Normalize(e);err==nil { t.Fatal("unknown field accepted") }
}

func TestResolveExtensionFilter(t *testing.T) {
	v1 := ExtensionSchema{Namespace: "inventory", Version: 1, Fields: map[string]ExtensionField{
		"serial": {Kind: FieldString, Indexed: true},
		"private": {Kind: FieldString},
	}}
	v2 := ExtensionSchema{Namespace: "inventory", Version: 2, Fields: map[string]ExtensionField{
		"serial": v1.Fields["serial"], "private": v1.Fields["private"],
		"count": {Kind: FieldInteger, Indexed: true},
	}}
	schemas := []ExtensionSchema{v1, v2}
	for _, tc := range []struct {
		filter ExtensionFilter
		want []int64
	}{
		{ExtensionFilter{Namespace: "inventory", Field: "serial"}, []int64{1, 2}},
		{ExtensionFilter{Namespace: "inventory", Field: "serial", Version: 2}, []int64{2}},
		{ExtensionFilter{Namespace: "inventory", Field: "count"}, []int64{2}},
		{ExtensionFilter{Namespace: "inventory", Field: "count", Version: 1}, nil},
		{ExtensionFilter{Namespace: "inventory", Field: "private"}, nil},
		{ExtensionFilter{Namespace: "unknown", Field: "serial"}, nil},
		{ExtensionFilter{Namespace: "inventory", Field: "serial", Version: -1}, nil},
	} {
		got, _, err := ResolveExtensionFilter(schemas, tc.filter)
		if tc.want == nil {
			if err == nil { t.Fatalf("invalid filter accepted: %+v", tc.filter) }
			continue
		}
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("versions = %v, want %v (%v)", got, tc.want, err)
		}
	}
	v2.Fields["serial"] = ExtensionField{Kind: FieldInteger, Indexed: true}
	if _, _, err := ResolveExtensionFilter(schemas, ExtensionFilter{Namespace: "inventory", Field: "serial"}); err == nil {
		t.Fatal("incompatible definitions accepted")
	}
}
