package protocol

import (
	"encoding/json"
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

func TestExtensionRequiredFieldsAndIndexedFilters(t *testing.T) {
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
	if _,err:=s.NormalizeFilter(ExtensionFilter{Namespace:s.Namespace,Version:1,Field:"quantity",Value:json.RawMessage("2")});err==nil {
		t.Fatal("unindexed filter accepted")
	}
	if _,err:=s.NormalizeFilter(ExtensionFilter{Namespace:s.Namespace,Version:1,Field:"serial",Value:json.RawMessage(`"ABC"`)});err!=nil { t.Fatal(err) }
	if _, err := s.NormalizeFilter(ExtensionFilter{Namespace: s.Namespace, Field: "serial", Value: json.RawMessage(`"ABC"`)}); err != nil {
		t.Fatal(err)
	}
}
