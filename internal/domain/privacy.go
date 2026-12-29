package domain

import (
	"errors"
	"regexp"
	"strings"
)

// ErrPrivateMarkers does not expose the original input.
var ErrPrivateMarkers = errors.New("content contains unresolved private markers")

var privateMarkerRegex = regexp.MustCompile(`(?i)</?private>`)

const privateRedaction = "[REDACTED]"

// ContainsPrivateMarker detects even unmatched delimiters.
func ContainsPrivateMarker(value string) bool {
	return privateMarkerRegex.MatchString(value)
}

// RedactText validates pairs and replaces complete regions. Ambiguous nested
// or incomplete regions are rejected without returning partial public text.
func RedactText(value string) (string, error) {
	var out strings.Builder
	open := false
	copied := 0
	for _, match := range privateMarkerRegex.FindAllStringIndex(value, -1) {
		closing := strings.HasPrefix(value[match[0]:match[1]], "</")
		if closing != open {
			return "", ErrPrivateMarkers
		}
		if closing {
			copied = match[1]
		} else {
			out.WriteString(value[copied:match[0]])
			out.WriteString(privateRedaction)
		}
		open = !open
	}
	if open {
		return "", ErrPrivateMarkers
	}
	out.WriteString(value[copied:])
	return strings.TrimSpace(out.String()), nil
}
