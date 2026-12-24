// Package observationargs translates agent tool arguments to the public domain contract.
package observationargs

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func writeArguments(args map[string]any, title, content *string) (protocol.ObservationWriteMode, protocol.ObservationContentFormat, error) {
	var mode protocol.ObservationWriteMode
	var format protocol.ObservationContentFormat
	if raw, ok := args["write_mode"]; ok {
		value, ok := raw.(string)
		if !ok || value == "" {
			return mode, format, fmt.Errorf("write_mode must be capture or exact")
		}
		mode = protocol.ObservationWriteMode(value)
	}
	if raw, ok := args["content_format"]; ok {
		value, ok := raw.(string)
		if !ok || value == "" {
			return mode, format, fmt.Errorf("content_format must be json")
		}
		format = protocol.ObservationContentFormat(value)
	}
	return mode, format, protocol.ValidateObservationWrite(mode, format, title, content)
}

func requestID(args map[string]any, required bool) (string, error) {
	if raw, ok := args["request_id"]; ok {
		value, ok := raw.(string)
		if !ok || strings.TrimSpace(value) == "" {
			return "", fmt.Errorf("request_id must be a nonempty string")
		}
		return value, nil
	}
	if required {
		return "", fmt.Errorf("strict or exact writes require a stable request_id; reuse it for retries")
	}
	return uuid.NewString(), nil
}

func stringField(args map[string]any, name string) (string, error) {
	raw, ok := args[name]
	if !ok {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", name)
	}
	return value, nil
}

// Tags parses the comma-separated agent tool representation. Explicit empty
// replacement lists are represented separately in Update.
func Tags(value string) []string {
	var tags []string
	for _, part := range strings.Split(value, ",") {
		if tag := strings.TrimSpace(part); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

func extensions(args map[string]any) (protocol.Extensions, error) {
	if _, ok := args["extensions"]; !ok {
		return nil, nil
	}
	raw, err := stringField(args, "extensions")
	if err != nil {
		return nil, err
	}
	var out protocol.Extensions
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return nil, fmt.Errorf("extensions must be a JSON object")
	}
	return out, nil
}

// Search uses the same typed extension filter contract on MCP and native agents.
func Search(args map[string]any, project string) (protocol.ObservationSearchInput, error) {
	out := protocol.ObservationSearchInput{ProjectID: project, Limit: 10}
	for name, dest := range map[string]*string{
		"query": &out.Query, "type": &out.Type, "scope": &out.Scope, "topic_key": &out.TopicKey,
	} {
		value, err := stringField(args, name)
		if err != nil {
			return out, err
		}
		*dest = value
	}
	for name, dest := range map[string]*[]string{"tags": &out.Tags, "prefer_tags": &out.PreferTags} {
		value, err := stringField(args, name)
		if err != nil {
			return out, err
		}
		*dest = Tags(value)
	}
	if raw, ok := args["limit"]; ok {
		n, ok := raw.(float64)
		if !ok || math.IsNaN(n) || math.Trunc(n) != n || n < 0 || n > float64(math.MaxInt32) {
			return out, fmt.Errorf("limit must be a nonnegative integer")
		}
		out.Limit = int(n)
	}
	if _, ok := args["extension_filters"]; ok {
		raw, err := stringField(args, "extension_filters")
		if err != nil {
			return out, err
		}
		if err := json.Unmarshal([]byte(raw), &out.ExtensionFilters); err != nil || out.ExtensionFilters == nil {
			return out, fmt.Errorf("extension_filters must be a JSON array")
		}
	}
	return out, nil
}

// Context builds the same context request for MCP and native agent tools.
func Context(args map[string]any) (protocol.ContextBuildInput, error) {
	var out protocol.ContextBuildInput
	for name, dest := range map[string]*string{
		"project": &out.ProjectID, "scope": &out.Scope, "topic_key": &out.TopicKey,
	} {
		value, err := stringField(args, name)
		if err != nil {
			return out, err
		}
		*dest = value
	}
	for name, dest := range map[string]*[]string{"tags": &out.Tags, "prefer_tags": &out.PreferTags} {
		value, err := stringField(args, name)
		if err != nil {
			return out, err
		}
		*dest = Tags(value)
	}
	if raw, ok := args["limit"]; ok {
		n, ok := raw.(float64)
		if !ok || math.IsNaN(n) || math.Trunc(n) != n || n < float64(math.MinInt32) || n > float64(math.MaxInt32) {
			return out, fmt.Errorf("limit must be an integer in the signed 32-bit range")
		}
		out.Limit = int(n)
	}
	return out, nil
}

// List decodes the single structured enumeration input shared by agent tools.
func List(args map[string]any) (protocol.ObservationListInput, error) {
	raw, err := stringField(args, "input")
	if err != nil {
		return protocol.ObservationListInput{}, err
	}
	return protocol.DecodeObservationListInput([]byte(raw))
}

// Create returns the input and logical request ID before resolving any session.
func Create(args map[string]any, project string) (protocol.ObservationCreateInput, string, error) {
	out := protocol.ObservationCreateInput{ProjectID: project}
	for name, dest := range map[string]*string{
		"title": &out.Title, "content": &out.Content, "type": &out.Type, "scope": &out.Scope, "topic_key": &out.TopicKey,
	} {
		value, err := stringField(args, name)
		if err != nil {
			return out, "", err
		}
		*dest = value
	}
	if out.Type == "" {
		out.Type = "manual"
	}
	rawTags, err := stringField(args, "tags")
	if err != nil {
		return out, "", err
	}
	out.Tags = Tags(rawTags)
	if _, ok := args["mode"]; ok {
		mode, err := stringField(args, "mode")
		if err != nil {
			return out, "", err
		}
		out.Mode = protocol.ObservationCreateMode(mode)
		if out.Mode != protocol.CreateConsolidate && out.Mode != protocol.CreateStrict {
			return out, "", fmt.Errorf("mode must be consolidate or strict")
		}
	}
	out.WriteMode, out.ContentFormat, err = writeArguments(args, &out.Title, &out.Content)
	if err != nil {
		return out, "", err
	}
	out.Extensions, err = extensions(args)
	if err != nil {
		return out, "", err
	}
	if err := out.Validate(); err != nil {
		return out, "", err
	}
	id, err := requestID(args, out.Mode == protocol.CreateStrict || out.WriteMode == protocol.WriteExact)
	return out, id, err
}

// RequireProject prevents a reference from targeting a different workspace.
func RequireProject(ref protocol.ResourceRef, project string) error {
	if project == "" || ref.ProjectID != project {
		return &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "observation reference does not belong to the validated project"}
	}
	return nil
}

// Update preserves omitted fields and validates all supplied write options.
func Update(args map[string]any) (protocol.ObservationUpdateInput, string, error) {
	var out protocol.ObservationUpdateInput
	raw, err := stringField(args, "ref")
	if err != nil {
		return out, "", err
	}
	out.Ref, err = protocol.ParseResourceRef(raw)
	if err != nil {
		return out, "", err
	}
	c := &out.Changes
	for name, dest := range map[string]**string{
		"title": &c.Title, "content": &c.Content, "type": &c.Type, "scope": &c.Scope, "topic_key": &c.TopicKey,
	} {
		if _, ok := args[name]; !ok {
			continue
		}
		value, err := stringField(args, name)
		if err != nil {
			return out, "", err
		}
		*dest = &value
	}
	if _, ok := args["tags"]; ok {
		raw, err := stringField(args, "tags")
		if err != nil {
			return out, "", err
		}
		tags := append([]string{}, Tags(raw)...)
		c.Tags = &tags
	}
	ext, err := extensions(args)
	if err != nil {
		return out, "", err
	}
	if ext != nil {
		c.Extensions = &ext
	}
	if raw, ok := args["expected_revision"]; ok {
		n, ok := raw.(float64)
		if !ok || math.IsNaN(n) || n < 1 || math.Trunc(n) != n || n > float64(1<<53-1) {
			return out, "", fmt.Errorf("expected_revision must be a positive integer")
		}
		revision := int(n)
		if float64(revision) != n {
			return out, "", fmt.Errorf("expected_revision exceeds the supported integer range")
		}
		out.ExpectedRevision = &revision
	}
	if c.Title == nil && c.Content == nil && c.Type == nil && c.Scope == nil &&
		c.TopicKey == nil && c.Tags == nil && c.Extensions == nil {
		return out, "", fmt.Errorf("provide at least one field to update")
	}
	out.WriteMode, out.ContentFormat, err = writeArguments(args, c.Title, c.Content)
	if err != nil {
		return out, "", err
	}
	id, err := requestID(args, out.WriteMode == protocol.WriteExact)
	return out, id, err
}
