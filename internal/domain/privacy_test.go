package domain

import (
	"errors"
	"reflect"
	"testing"
)

func TestRedactTextRejectsAmbiguousRegions(t *testing.T) {
	for _, tc := range []struct {
		input, want string
	}{
		{"  public <private>hidden</private> text  ", "public [REDACTED] text"},
		{"<PRIVATE>one\ntwo</PRIVATE><private>three</private>", "[REDACTED][REDACTED]"},
		{"plain", "plain"},
	} {
		got, err := RedactText(tc.input)
		if err != nil || got != tc.want {
			t.Fatalf("redaction = %q (%v), want %q", got, err, tc.want)
		}
	}
	for _, input := range []string{
		"public <private>secret",
		"secret</private> public",
		"<private>outer<private>inner</private></private>",
		"</private><private>",
	} {
		got, err := RedactText(input)
		if !errors.Is(err, ErrPrivateMarkers) || got != "" {
			t.Fatalf("ambiguous region returned public text: %q (%v)", got, err)
		}
	}
}

func TestSuggestionsDependOnlyOnPublicText(t *testing.T) {
	want := mustSuggest(t, "manual", "Public note", "ordinary prose")
	for _, tc := range []struct {
		typ, title, content string
	}{
		{"manual <private>bugfix</private>", "Public note", "ordinary prose"},
		{"manual", "Public <PRIVATE>architecture redis</PRIVATE> note", "ordinary prose"},
		{"manual", "Public note", "ordinary <private>panic postgres\nauthentication</private> prose"},
		{"manual", "Public note", "ordinary <private>security configuration</private> prose"},
		{"manual", "Public note", "ordinary <private>one</private><private>two</private> prose"},
	} {
		got, err := Suggest(tc.typ, tc.title, tc.content)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("private input influenced suggestions: %+v (%v), want %+v", got, err, want)
		}
	}
	for _, fields := range [][3]string{
		{"<private>secret", "Public note", "ordinary prose"},
		{"manual", "Public note</private>", "ordinary prose"},
		{"manual", "Public note", "<private>outer<private>inner</private></private>"},
	} {
		got, err := Suggest(fields[0], fields[1], fields[2])
		if !errors.Is(err, ErrPrivateMarkers) || got.TopicKey != "" || got.Tags != nil {
			t.Fatalf("ambiguous private input produced suggestions: %+v (%v)", got, err)
		}
	}
}
