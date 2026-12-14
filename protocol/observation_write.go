package protocol

import (
	"encoding/json"
	"unicode/utf8"
)

// ObservationWriteMode controls whether text may be transformed during writes.
// Capture is the existing memory behavior. Exact preserves supplied text or
// rejects the write; it is independent of strict identity creation.
type ObservationWriteMode string

const (
	WriteCapture ObservationWriteMode = "capture"
	WriteExact   ObservationWriteMode = "exact"
)

// ObservationContentFormat optionally validates the supplied exact content.
// This is a per-write assertion, not a stored format or business schema.
type ObservationContentFormat string

const ContentJSON ObservationContentFormat = "json"

// ValidateObservationWrite validates the public options and supplied text.
// Installation-specific size and privacy checks are performed by the store.
func ValidateObservationWrite(mode ObservationWriteMode, format ObservationContentFormat, title, content *string) error {
	switch mode {
	case "", WriteCapture:
		if format != "" {
			return &Error{Code: CodeInvalidRequest, Message: "content_format requires exact write mode"}
		}
		return nil
	case WriteExact:
	default:
		return &Error{Code: CodeInvalidRequest, Message: "write_mode must be capture or exact"}
	}
	if title == nil && content == nil {
		return &Error{Code: CodeInvalidRequest, Message: "exact write requires a supplied title or content"}
	}
	for _, value := range []*string{title, content} {
		if value != nil && !utf8.ValidString(*value) {
			return &Error{Code: CodeInvalidContent, Message: "exact text must be valid UTF-8"}
		}
	}
	switch format {
	case "":
	case ContentJSON:
		if content == nil {
			return &Error{Code: CodeInvalidRequest, Message: "content_format requires supplied content"}
		}
		if !json.Valid([]byte(*content)) {
			return &Error{Code: CodeInvalidContent, Message: "content is not valid JSON"}
		}
	default:
		return &Error{Code: CodeInvalidRequest, Message: "unsupported content_format"}
	}
	return nil
}
