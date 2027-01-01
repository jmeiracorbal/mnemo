// Package toolargs decodes the common agent tool arguments into the public domain contract.
package toolargs

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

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

// requestID validates a caller-supplied identity. Only the transport assigns
// an absent optional ID, after it has verified the invocation.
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
	return "", nil
}

// tags parses the comma-separated agent tool representation. Explicit empty
// replacement lists are represented separately in Update.
func tags(value string) []string {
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
	raw, err := String(args, "extensions")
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
func Search(args map[string]any) (protocol.ObservationSearchInput, error) {
	out := protocol.ObservationSearchInput{}
	for name, dest := range map[string]*string{
		"query": &out.Query, "project": &out.ProjectID, "type": &out.Type, "scope": &out.Scope, "topic_key": &out.TopicKey,
	} {
		value, err := String(args, name)
		if err != nil {
			return out, err
		}
		*dest = value
	}
	for name, dest := range map[string]*[]string{"tags": &out.Tags, "prefer_tags": &out.PreferTags} {
		value, err := String(args, name)
		if err != nil {
			return out, err
		}
		*dest = tags(value)
	}
	var err error
	out.Limit, err = integer(args, "limit", 10, 0, math.MaxInt32)
	if err != nil {
		return out, err
	}
	if _, ok := args["provenance"]; ok {
		raw, err := String(args, "provenance")
		if err != nil {
			return out, err
		}
		var filter protocol.ProvenanceFilter
		if err := json.Unmarshal([]byte(raw), &filter); err != nil {
			return out, err
		}
		out.Provenance = &filter
	}
	if _, ok := args["extension_filters"]; ok {
		raw, err := String(args, "extension_filters")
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
		value, err := String(args, name)
		if err != nil {
			return out, err
		}
		*dest = value
	}
	for name, dest := range map[string]*[]string{"tags": &out.Tags, "prefer_tags": &out.PreferTags} {
		value, err := String(args, name)
		if err != nil {
			return out, err
		}
		*dest = tags(value)
	}
	var err error
	out.Limit, err = integer(args, "limit", 0, math.MinInt32, math.MaxInt32)
	if err != nil {
		return out, err
	}
	return out, nil
}

// List decodes the single structured enumeration input shared by agent tools.
func List(args map[string]any) (protocol.ObservationListInput, error) {
	raw, err := String(args, "input")
	if err != nil {
		return protocol.ObservationListInput{}, err
	}
	return protocol.DecodeObservationListInput([]byte(raw))
}

// Create decodes the input and optional caller-supplied request ID.
func Create(args map[string]any, project string) (protocol.ObservationCreateInput, string, error) {
	out := protocol.ObservationCreateInput{ProjectID: project}
	for name, dest := range map[string]*string{
		"title": &out.Title, "content": &out.Content, "type": &out.Type, "scope": &out.Scope, "topic_key": &out.TopicKey,
	} {
		value, err := String(args, name)
		if err != nil {
			return out, "", err
		}
		*dest = value
	}
	if out.Type == "" {
		out.Type = "manual"
	}
	rawTags, err := String(args, "tags")
	if err != nil {
		return out, "", err
	}
	out.Tags = tags(rawTags)
	if _, ok := args["mode"]; ok {
		mode, err := String(args, "mode")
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

// Update preserves omitted fields and validates all supplied write options.
func Update(args map[string]any) (protocol.ObservationUpdateInput, string, error) {
	var out protocol.ObservationUpdateInput
	var err error
	out.Ref, err = Reference(args)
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
		value, err := String(args, name)
		if err != nil {
			return out, "", err
		}
		*dest = &value
	}
	if _, ok := args["tags"]; ok {
		raw, err := String(args, "tags")
		if err != nil {
			return out, "", err
		}
		tags := append([]string{}, tags(raw)...)
		c.Tags = &tags
	}
	ext, err := extensions(args)
	if err != nil {
		return out, "", err
	}
	if ext != nil {
		c.Extensions = &ext
	}
	if _, ok := args["expected_revision"]; ok {
		maxRevision := int64(1<<53 - 1)
		if strconv.IntSize == 32 {
			maxRevision = math.MaxInt32
		}
		revision, err := integer(args, "expected_revision", 0, 1, maxRevision)
		if err != nil {
			return out, "", err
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

func Reference(args map[string]any) (protocol.ResourceRef, error) {
	raw, err := RequiredString(args, "ref")
	if err != nil {
		return protocol.ResourceRef{}, err
	}
	return protocol.ParseResourceRef(raw)
}

type TopicSuggestion struct {
	Type, Title, Content string
}

func Suggestion(args map[string]any) (TopicSuggestion, error) {
	var out TopicSuggestion
	for name, dest := range map[string]*string{"type": &out.Type, "title": &out.Title, "content": &out.Content} {
		value, err := String(args, name)
		if err != nil {
			return out, err
		}
		*dest = value
	}
	if strings.TrimSpace(out.Title) == "" && strings.TrimSpace(out.Content) == "" {
		return out, fmt.Errorf("provide title or content to suggest a topic_key")
	}
	return out, nil
}

func Timeline(args map[string]any) (protocol.ObservationTimelineInput, error) {
	var out protocol.ObservationTimelineInput
	var err error
	out.Ref, err = Reference(args)
	if err != nil {
		return out, err
	}
	out.Before, err = integer(args, "before", 5, 0, math.MaxInt32)
	if err != nil {
		return out, err
	}
	out.After, err = integer(args, "after", 5, 0, math.MaxInt32)
	return out, err
}

// Passive preserves the transport's source default while rejecting invalid types.
func Passive(args map[string]any, project, defaultSource string) (protocol.CapturePassiveInput, error) {
	out := protocol.CapturePassiveInput{ProjectID: project}
	var err error
	out.Content, err = RequiredString(args, "content")
	if err != nil {
		return out, err
	}
	out.Source, err = String(args, "source")
	if err != nil {
		return out, err
	}
	if out.Source == "" {
		out.Source = defaultSource
	}
	return out, nil
}
