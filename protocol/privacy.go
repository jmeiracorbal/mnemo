package protocol

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/domain"
)

// RedactCaptureText maps the shared domain redaction failure to a definitive
// public privacy rejection, without exposing the original input.
func RedactCaptureText(value string) (string, error) {
	public, err := domain.RedactText(value)
	if err != nil {
		return "", &Error{Code: CodePrivacyRestricted, Message: err.Error()}
	}
	return public, nil
}

// RequirePublicText rejects private delimiters in exact writes.
func RequirePublicText(value string) error {
	if domain.ContainsPrivateMarker(value) {
		return &Error{Code: CodePrivacyRestricted, Message: "exact text contains private markers and cannot be stored"}
	}
	return nil
}

// PrepareJSONContent applies the same privacy policy to decoded JSON strings
// for both write modes. Exact mode rejects markers without changing bytes;
// capture mode redacts values while preserving keys and numeric precision.
func PrepareJSONContent(raw string, mode ObservationWriteMode) (string, error) {
	if err := ValidateObservationWrite(mode, ContentJSON, nil, &raw); err != nil {
		return "", err
	}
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
			return "", &Error{Code: CodeInvalidContent, Message: "invalid JSON content"}
		}
		value, ok := token.(string)
		if !ok || !domain.ContainsPrivateMarker(value) {
			continue
		}
		if mode == WriteExact {
			return "", RequirePublicText(value)
		}
		end := int(decoder.InputOffset())
		if strings.HasPrefix(strings.TrimLeft(raw[end:], " \t\r\n"), ":") {
			return "", &Error{Code: CodePrivacyRestricted, Message: "JSON content contains a private object key"}
		}
		redacted, err := RedactCaptureText(value)
		if err != nil {
			return "", err
		}
		encoded, err := json.Marshal(redacted)
		if err != nil {
			return "", err
		}
		offset := strings.IndexByte(raw[before:end], '"')
		if offset < 0 {
			return "", &Error{Code: CodeInvalidContent, Message: "invalid JSON string"}
		}
		start := before + offset
		out.WriteString(raw[copied:start])
		out.Write(encoded)
		copied = end
	}
}
