package protocol

import (
	"errors"
	"testing"
)

func TestValidateObservationWrite(t *testing.T) {
	valid, invalid, invalidUTF8 := "  { \"x\": 1 }\n", "{", string([]byte{0xff})
	for _, tc := range []struct {
		mode ObservationWriteMode
		format ObservationContentFormat
		content *string
		code ErrorCode
	}{
		{"", "", &invalid, ""},
		{WriteExact, ContentJSON, &valid, ""},
		{WriteExact, "", &invalid, ""},
		{WriteExact, ContentJSON, &invalid, CodeInvalidContent},
		{WriteExact, "", &invalidUTF8, CodeInvalidContent},
		{WriteExact, ContentJSON, nil, CodeInvalidRequest},
		{WriteCapture, ContentJSON, &valid, ""},
		{WriteCapture, ContentJSON, &invalid, CodeInvalidContent},
		{WriteCapture, ContentJSON, nil, CodeInvalidRequest},
		{WriteCapture, ContentJSON, &invalidUTF8, CodeInvalidContent},
		{"unknown", "", &valid, CodeInvalidRequest},
		{WriteExact, "yaml", &valid, CodeInvalidRequest},
	} {
		err := ValidateObservationWrite(tc.mode, tc.format, nil, tc.content)
		if tc.code == "" {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != tc.code {
			t.Fatalf("expected %s, got %v", tc.code, err)
		}
	}
}
