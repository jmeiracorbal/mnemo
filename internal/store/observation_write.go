package store

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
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
			if _, err := prepareJSONContent(*content, mode); err != nil {
				return prepared, err
			}
		}
		return observationWriteText{title: title, content: content}, nil
	}
	if title != nil {
		value, err := redactCaptureText(*title)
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
			value, err = prepareJSONContent(*content, mode)
		case "":
			value, err = redactCaptureText(*content)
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

var privateMarkerRegex = regexp.MustCompile(`(?i)</?private>`)

// Validate the delimiters before using the shared ordinary redaction. Nested
// or incomplete regions are ambiguous under the paired-marker policy.
func redactCaptureText(value string) (string, error) {
	open := false
	for _, marker := range privateMarkerRegex.FindAllString(value, -1) {
		closing := strings.HasPrefix(marker, "</")
		if closing != open {
			return "", &protocol.Error{Code: protocol.CodePrivacyRestricted, Message: "content contains unresolved private markers"}
		}
		open = !open
	}
	if open {
		return "", &protocol.Error{Code: protocol.CodePrivacyRestricted, Message: "content contains unresolved private markers"}
	}
	return stripPrivateTags(value), nil
}

func containsPrivateMarker(value string) bool {
	// Exact writes must not retain private delimiters, including incomplete
	// pairs that the ordinary capture regex cannot redact safely.
	return privateMarkerRegex.MatchString(value)
}

func privateContentError() error {
	// Do not echo the rejected private input in the durable command result.
	return &protocol.Error{Code: protocol.CodePrivacyRestricted, Message: "exact text contains private markers and cannot be stored"}
}

// prepareJSONContent applies the same privacy policy to decoded JSON strings
// for both write modes. Exact mode rejects markers without changing bytes;
// capture mode redacts values while preserving keys and numeric precision.
func prepareJSONContent(raw string, mode protocol.ObservationWriteMode) (string, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var out strings.Builder
	copied := 0
	for {
		before := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			out.WriteString(raw[copied:])
			return out.String(), nil
		}
		if err != nil {
			return "", &protocol.Error{Code: protocol.CodeInvalidContent, Message: "invalid JSON content"}
		}
		value, ok := token.(string)
		if !ok || !containsPrivateMarker(value) {
			continue
		}
		if mode == protocol.WriteExact {
			return "", privateContentError()
		}
		end := int(decoder.InputOffset())
		if strings.HasPrefix(strings.TrimLeft(raw[end:], " \t\r\n"), ":") {
			return "", &protocol.Error{Code: protocol.CodePrivacyRestricted, Message: "JSON content contains a private object key"}
		}
		redacted, err := redactCaptureText(value)
		if err != nil {
			return "", err
		}
		encoded, err := json.Marshal(redacted)
		if err != nil {
			return "", err
		}
		offset := strings.IndexByte(raw[before:end], '"')
		if offset < 0 {
			return "", &protocol.Error{Code: protocol.CodeInvalidContent, Message: "invalid JSON string"}
		}
		start := before + offset
		out.WriteString(raw[copied:start])
		out.Write(encoded)
		copied = end
	}
}
