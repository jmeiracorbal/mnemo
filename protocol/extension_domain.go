package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"math"
	"regexp"
	"strconv"
)

// FieldKind is the native scalar type of an installation-defined field.
type FieldKind string

const (
	FieldString FieldKind = "string"
	FieldInteger FieldKind = "integer"
	FieldNumber FieldKind = "number"
	FieldBoolean FieldKind = "boolean"
	FieldReference FieldKind = "reference"
)

type ExtensionField struct {
	Kind FieldKind `json:"kind" toml:"kind"`
	Required bool `json:"required,omitempty" toml:"required"`
	Indexed bool `json:"indexed,omitempty" toml:"indexed"`
	Unique bool `json:"unique,omitempty" toml:"unique"`
}

// ExtensionSchema is an immutable installation-level definition. New versions
// can add optional fields; existing fields retain their type and constraints.
type ExtensionSchema struct {
	Namespace string `json:"namespace"`
	Version int64 `json:"version"`
	Fields map[string]ExtensionField `json:"fields"`
}

type Extension struct {
	Version int64 `json:"version"`
	Fields map[string]json.RawMessage `json:"fields"`
}

type Extensions map[string]Extension

// ExtensionFilter selects an indexed field. Version zero (omitted) selects
// every registered version containing the same compatible field definition.
type ExtensionFilter struct {
	Namespace string `json:"namespace"`
	Version int64 `json:"version,omitempty"`
	Field string `json:"field"`
	Operator FilterOperator `json:"operator,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
	Values []json.RawMessage `json:"values,omitempty"`
}

// FilterOperator specifies typed equality, membership or ordering.
type FilterOperator string

const (
	FilterEqual FilterOperator = "eq"
	FilterIn FilterOperator = "in"
	FilterGreater FilterOperator = "gt"
	FilterGreaterEqual FilterOperator = "gte"
	FilterLess FilterOperator = "lt"
	FilterLessEqual FilterOperator = "lte"
)

type ExtensionSchemaListOutput struct {
	Schemas []ExtensionSchema `json:"schemas"`
}

var extensionName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func extensionError(format string, args ...any) error {
	return &Error{Code: CodeInvalidRequest, Message: fmt.Sprintf(format,args...)}
}

func (s ExtensionSchema) Validate() error {
	if !extensionName.MatchString(s.Namespace) || s.Version < 1 || len(s.Fields)==0 {
		return extensionError("extension schema requires a namespace, positive version and fields")
	}
	for name,field:=range s.Fields {
		if !extensionName.MatchString(name) {
			return extensionError("invalid extension field name %q",name)
		}
		switch field.Kind {
		case FieldString,FieldInteger,FieldNumber,FieldBoolean,FieldReference:
		default: return extensionError("unsupported kind for %s.%s",s.Namespace,name)
		}
		if field.Unique && !field.Indexed {
			return extensionError("unique field %s.%s must be indexed",s.Namespace,name)
		}
	}
	return nil
}

// ValidateSuccessor preserves existing definitions and requires explicit
// version progression. Existing observations are never migrated implicitly.
func (s ExtensionSchema) ValidateSuccessor(previous ExtensionSchema) error {
	if err:=previous.Validate();err!=nil { return err }
	if err:=s.Validate();err!=nil { return err }
	if s.Namespace!=previous.Namespace || previous.Version==math.MaxInt64 || s.Version!=previous.Version+1 {
		return extensionError("extension schema versions must be consecutive in the same namespace")
	}
	for name,field:=range previous.Fields {
		if next,ok:=s.Fields[name];!ok||next!=field {
			return extensionError("cannot remove or redefine existing field %s.%s",s.Namespace,name)
		}
	}
	for name,field:=range s.Fields {
		if _,ok:=previous.Fields[name];!ok&&field.Required {
			return extensionError("new field %s.%s must be optional",s.Namespace,name)
		}
	}
	return nil
}

// Normalize produces a canonical JSON scalar. Values are never coerced from
// strings to numbers, and null is not a value: omit optional fields instead.
func (f ExtensionField) Normalize(raw json.RawMessage) (json.RawMessage,error) {
	raw=bytes.TrimSpace(raw)
	if !json.Valid(raw)||bytes.Equal(raw,[]byte("null")) {
		return nil,extensionError("extension value must be a non-null JSON scalar")
	}
	var value any
	switch f.Kind {
	case FieldString:
		var v string
		if err:=json.Unmarshal(raw,&v);err!=nil { return nil,extensionError("expected string") }
		value=v
	case FieldInteger:
		v,err:=strconv.ParseInt(string(raw),10,64)
		if err!=nil { return nil,extensionError("expected signed 64-bit integer") }
		value=v
	case FieldNumber:
		var v float64
		if err:=json.Unmarshal(raw,&v);err!=nil||math.IsNaN(v)||math.IsInf(v,0) {
			return nil,extensionError("expected finite number")
		}
		if v==0 { v=0 }
		value=v
	case FieldBoolean:
		var v bool
		if err:=json.Unmarshal(raw,&v);err!=nil { return nil,extensionError("expected boolean") }
		value=v
	case FieldReference:
		var v ResourceRef
		if err:=json.Unmarshal(raw,&v);err!=nil { return nil,err }
		value=v
	default: return nil,extensionError("unsupported extension field kind")
	}
	return json.Marshal(value)
}

// Normalize validates one attached namespace against its exact registered
// version, including required fields. Empty attachments are not permitted.
func (s ExtensionSchema) Normalize(ext Extension) (Extension,error) {
	if err:=s.Validate();err!=nil { return Extension{},err }
	if ext.Version!=s.Version||len(ext.Fields)==0 {
		return Extension{},extensionError("extension %s requires version %d and at least one field",s.Namespace,s.Version)
	}
	out:=Extension{Version:s.Version,Fields:make(map[string]json.RawMessage,len(ext.Fields))}
	for name,raw:=range ext.Fields {
		field,ok:=s.Fields[name]
		if !ok { return Extension{},extensionError("unknown field %s.%s",s.Namespace,name) }
		value,err:=field.Normalize(raw)
		if err!=nil { return Extension{},fmt.Errorf("%s.%s: %w",s.Namespace,name,err) }
		out.Fields[name]=value
	}
	for name,field:=range s.Fields {
		if _,ok:=out.Fields[name];field.Required&&!ok {
			return Extension{},extensionError("missing required field %s.%s",s.Namespace,name)
		}
	}
	return out,nil
}

// ResolveExtensionFilter selects compatible registered definitions without
// changing historical observations. Missing fields are excluded, not coerced.
func ResolveExtensionFilter(schemas []ExtensionSchema, filter ExtensionFilter) ([]int64, ExtensionField, error) {
	var versions []int64
	var definition ExtensionField
	if filter.Version < 0 {
		return nil, definition, &Error{Code: CodeInvalidRequest, Message: "extension filter version must be nonnegative"}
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
			return nil, definition, &Error{Code: CodeInvalidRequest, Message: "extension filter field is not indexed"}
		}
		if len(versions) != 0 && field != definition {
			return nil, definition, &Error{Code: CodeInvalidRequest, Message: "incompatible extension filter field definitions"}
		}
		definition = field
		versions = append(versions, schema.Version)
	}
	if len(versions) == 0 {
		return nil, definition, &Error{Code: CodeInvalidRequest, Message: "extension filter requires a registered indexed field"}
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })
	return versions, definition, nil
}
