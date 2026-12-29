package store

import (
	"fmt"
	"unicode/utf8"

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
			if value != nil {
				if err := protocol.RequirePublicText(*value); err != nil {
					return prepared, err
				}
			}
		}
		if content != nil && len(*content) > s.cfg.MaxObservationLength {
			return prepared, &protocol.Error{
				Code: protocol.CodeContentTooLarge,
				Message: fmt.Sprintf("content is %d UTF-8 bytes; maximum is %d", len(*content), s.cfg.MaxObservationLength),
			}
		}
		if format == protocol.ContentJSON {
			if _, err := protocol.PrepareJSONContent(*content, mode); err != nil {
				return prepared, err
			}
		}
		return observationWriteText{title: title, content: content}, nil
	}
	if title != nil {
		value, err := protocol.RedactCaptureText(*title)
		if err != nil {
			return prepared, err
		}
		prepared.title = &value
	}
	if content != nil {
		var value string
		var err error
		switch format {
		case protocol.ContentJSON:
			value, err = protocol.PrepareJSONContent(*content, mode)
		case "":
			value, err = protocol.RedactCaptureText(*content)
		default:
			return prepared, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "unsupported content_format"}
		}
		if err != nil {
			return prepared, err
		}
		if len(value) > s.cfg.MaxObservationLength {
			value = truncateUTF8Bytes(value, s.cfg.MaxObservationLength, "... [truncated]")
		}
		prepared.content = &value
	}
	return prepared, nil
}

// truncateUTF8Bytes preserves the configured byte prefix without splitting a rune.
func truncateUTF8Bytes(value string, limit int, suffix string) string {
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit] + suffix
}
