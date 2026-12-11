package mcp

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func observationWriteArguments(args map[string]any, title, content *string) (protocol.ObservationWriteMode, protocol.ObservationContentFormat, error) {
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

func observationWriteRequestID(args map[string]any, required bool) (string, error) {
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
