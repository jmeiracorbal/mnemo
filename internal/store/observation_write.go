package store

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

type observationWriteText struct {
	title, content *string
}

// prepareObservationWrite is the single text preparation path for creation and
// updates. A nil input means an unchanged field. Exact writes never pass
// through the ordinary capture transformations.
func (s *Store) prepareObservationWrite(mode protocol.ObservationWriteMode, format protocol.ObservationContentFormat, title, content *string) (observationWriteText, error) {
	var prepared observationWriteText
	if err := protocol.ValidateObservationWrite(mode, format, title, content); err != nil {
		return prepared, err
	}
	if mode == protocol.WriteExact {
		for _, value := range []*string{title, content} {
			if value != nil && containsPrivateMarker(*value) {
				return prepared, privateContentError()
			}
		}
		if content != nil && len(*content) > s.cfg.MaxObservationLength {
			return prepared, &protocol.Error{
				Code: protocol.CodeContentTooLarge,
				Message: fmt.Sprintf("content is %d UTF-8 bytes; maximum is %d", len(*content), s.cfg.MaxObservationLength),
			}
		}
		if format == protocol.ContentJSON {
			if err := validateJSONPrivacy(*content); err != nil {
				return prepared, err
			}
		}
		return observationWriteText{title: title, content: content}, nil
	}
	if title != nil {
		value := stripPrivateTags(*title)
		prepared.title = &value
	}
	if content != nil {
		value := stripPrivateTags(*content)
		if len(value) > s.cfg.MaxObservationLength {
			value = value[:s.cfg.MaxObservationLength] + "... [truncated]"
		}
		prepared.content = &value
	}
	return prepared, nil
}

func containsPrivateMarker(value string) bool {
	// Exact writes must not retain private delimiters, including incomplete
	// pairs that the ordinary capture regex cannot redact safely.
	value = strings.ToLower(value)
	return strings.Contains(value, "<private>") || strings.Contains(value, "</private>")
}

func privateContentError() error {
	// Do not echo the rejected private input in the durable command result.
	return &protocol.Error{Code: protocol.CodePrivacyRestricted, Message: "exact text contains private markers and cannot be stored"}
}

func validateJSONPrivacy(content string) error {
	// Validate decoded JSON strings and keys as well as raw text so escapes
	// cannot hide private markers. Never reserialize the original document.
	decoder := json.NewDecoder(strings.NewReader(content))
	decoder.UseNumber()
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return &protocol.Error{Code: protocol.CodeInvalidContent, Message: "content is not valid JSON"}
		}
		if value, ok := token.(string); ok && containsPrivateMarker(value) {
			return privateContentError()
		}
	}
}
