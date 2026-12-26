package toolargs

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestIntegerFieldsRejectInvalidJSONNumbers(t *testing.T) {
	decoders := []struct {
		name, field string
		decode func(map[string]any) error
	}{
		{"search", "limit", func(a map[string]any) error { _, err := Search(a); return err }},
		{"context", "limit", func(a map[string]any) error { _, err := Context(a); return err }},
		{"stats", "limit", func(a map[string]any) error { _, err := TagStats(a); return err }},
		{"stats", "min_count", func(a map[string]any) error { _, err := TagStats(a); return err }},
		{"stats", "max_count", func(a map[string]any) error { _, err := TagStats(a); return err }},
		{"related", "min_cooccurrence", func(a map[string]any) error { _, err := RelatedTags(a); return err }},
		{"related", "limit", func(a map[string]any) error { _, err := RelatedTags(a); return err }},
		{"timeline", "before", func(a map[string]any) error { _, err := Timeline(a); return err }},
		{"timeline", "after", func(a map[string]any) error { _, err := Timeline(a); return err }},
	}
	for _, tc := range decoders {
		t.Run(tc.name+"/"+tc.field, func(t *testing.T) {
			for _, bad := range []any{nil, "20", true, float64(3.7), float64(math.MaxInt32)+1, math.NaN(), math.Inf(1)} {
				args := map[string]any{"tag": "auth", "ref": "mnemo://stock/observations/obs-1", tc.field: bad}
				if err := tc.decode(args); err == nil || !strings.Contains(err.Error(), tc.field) {
					t.Fatalf("accepted %v: %v", bad, err)
				}
			}
			if tc.name != "context" {
				args := map[string]any{"tag": "auth", "ref": "mnemo://stock/observations/obs-1", tc.field: float64(-1)}
				if err := tc.decode(args); err == nil {
					t.Fatal("negative integer accepted")
				}
			}
		})
	}
}

func TestTagArgumentsPreserveOmittedAndExplicitValues(t *testing.T) {
	stats, err := TagStats(map[string]any{"project": "stock"})
	if err != nil || stats.ProjectID != "stock" || stats.Options.Limit != 20 || stats.Options.MinCount != 0 || !stats.Options.UnusedSince.IsZero() {
		t.Fatalf("stats defaults: %+v %v", stats, err)
	}
	stats, err = TagStats(map[string]any{"limit": float64(0), "min_count": float64(2), "max_count": float64(8), "sort_by": "alpha", "unused_since": "2026-01-01"})
	if err != nil || stats.Options.Limit != 0 || stats.Options.MinCount != 2 || stats.Options.MaxCount != 8 || stats.Options.SortBy != "alpha" ||
		!stats.Options.UnusedSince.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("stats arguments: %+v %v", stats, err)
	}
	related, err := RelatedTags(map[string]any{"tag": "auth"})
	if err != nil || related.Options.Limit != 20 || related.Options.MinCooccurrence != 1 || !related.Options.IncludeObservations || !related.Options.IncludeSessions {
		t.Fatalf("related defaults: %+v %v", related, err)
	}
	related, err = RelatedTags(map[string]any{"tag": "auth", "limit": float64(0), "include_observations": false, "since": "2026-01-01T12:00:00Z"})
	if err != nil || related.Options.Limit != 0 || related.Options.IncludeObservations || !related.Options.IncludeSessions ||
		!related.Options.Since.Equal(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("related arguments: %+v %v", related, err)
	}
	for _, args := range []map[string]any{
		{"tag": "auth", "include_observations": "false"},
		{"tag": "auth", "include_sessions": nil},
		{"tag": "auth", "include_observations": false, "include_sessions": false},
		{"tag": "auth", "since": "not a date"},
		{"tag": float64(1)},
	} {
		if _, err := RelatedTags(args); err == nil {
			t.Fatalf("accepted invalid related args: %+v", args)
		}
	}
	for _, args := range []map[string]any{
		{"project": true}, {"sort_by": nil}, {"sort_by": "invalid"}, {"unused_since": float64(1)}, {"unused_since": "2026-02-30"},
	} {
		if _, err := TagStats(args); err == nil {
			t.Fatalf("accepted invalid stats args: %+v", args)
		}
	}
}

func TestStringInputsRejectMalformedValues(t *testing.T) {
	for _, raw := range []any{nil, true, float64(1), []any{"x"}} {
		if _, err := Search(map[string]any{"project": raw}); err == nil {
			t.Fatalf("invalid project widened search: %v", raw)
		}
		if _, err := Suggestion(map[string]any{"title": "valid", "type": raw}); err == nil {
			t.Fatalf("invalid type accepted: %v", raw)
		}
		if _, err := Reference(map[string]any{"ref": raw}); err == nil {
			t.Fatalf("invalid reference accepted: %v", raw)
		}
		if _, err := Passive(map[string]any{"content": "valid", "source": raw}, "stock", "mcp-passive"); err == nil {
			t.Fatalf("invalid source accepted: %v", raw)
		}
		if _, err := MergeTags(map[string]any{"from": raw, "to": "target"}, "stock"); err == nil {
			t.Fatalf("invalid source tag accepted: %v", raw)
		}
	}
	if _, err := RequiredString(map[string]any{"content": "  "}, "content"); err == nil {
		t.Fatal("blank content accepted")
	}
	capture, err := Passive(map[string]any{"content": " exact content "}, "stock", "mcp-passive")
	if err != nil || capture.Content != " exact content " || capture.Source != "mcp-passive" {
		t.Fatalf("passive defaults: %+v %v", capture, err)
	}
	capture, err = Passive(map[string]any{"content": "content", "source": ""}, "stock", "mcp-passive")
	if err != nil || capture.Source != "mcp-passive" {
		t.Fatalf("empty optional source did not use its existing default: %+v %v", capture, err)
	}
	ctx, err := Context(map[string]any{"limit": float64(-2)})
	if err != nil || ctx.Limit != -2 {
		t.Fatalf("documented context default lost: %+v %v", ctx, err)
	}
}
