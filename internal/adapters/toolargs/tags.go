package toolargs

import (
	"fmt"
	"math"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// date accepts the documented RFC3339 and date-only formats.
func date(args map[string]any, name string) (time.Time, error) {
	value, err := String(args, name)
	if err != nil || value == "" {
		return time.Time{}, err
	}
	layout := time.RFC3339
	if len(value) == len("2006-01-02") {
		layout = "2006-01-02"
	}
	parsed, err := time.Parse(layout, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid %s format: use ISO8601 (RFC3339 or YYYY-MM-DD)", name)
	}
	return parsed, nil
}

func TagStats(args map[string]any) (protocol.TagStatsInput, error) {
	var out protocol.TagStatsInput
	var err error
	out.ProjectID, err = String(args, "project")
	if err != nil {
		return out, err
	}
	opts := &out.Options
	opts.SortBy, err = String(args, "sort_by")
	if err != nil {
		return out, err
	}
	switch opts.SortBy {
	case "", "freq", "stale", "alpha":
	default:
		return out, fmt.Errorf("invalid sort_by %q: accepted values are 'freq', 'stale', 'alpha'", opts.SortBy)
	}
	for name, dest := range map[string]*int{"min_count": &opts.MinCount, "max_count": &opts.MaxCount} {
		*dest, err = integer(args, name, 0, 0, math.MaxInt32)
		if err != nil {
			return out, err
		}
	}
	opts.Limit, err = integer(args, "limit", 20, 0, math.MaxInt32)
	if err != nil {
		return out, err
	}
	opts.UnusedSince, err = date(args, "unused_since")
	return out, err
}

func RelatedTags(args map[string]any) (protocol.TagRelatedInput, error) {
	var out protocol.TagRelatedInput
	var err error
	out.ProjectID, err = String(args, "project")
	if err != nil {
		return out, err
	}
	out.Tag, err = RequiredString(args, "tag")
	if err != nil {
		return out, err
	}
	opts := &out.Options
	opts.Limit, err = integer(args, "limit", 20, 0, math.MaxInt32)
	if err != nil {
		return out, err
	}
	opts.MinCooccurrence, err = integer(args, "min_cooccurrence", 1, 0, math.MaxInt32)
	if err != nil {
		return out, err
	}
	opts.IncludeObservations, err = boolean(args, "include_observations", true)
	if err != nil {
		return out, err
	}
	opts.IncludeSessions, err = boolean(args, "include_sessions", true)
	if err != nil {
		return out, err
	}
	if !opts.IncludeObservations && !opts.IncludeSessions {
		return out, fmt.Errorf("at least one of include_observations or include_sessions must be true")
	}
	opts.Since, err = date(args, "since")
	return out, err
}

func MergeTags(args map[string]any, project string) (protocol.TagMergeInput, error) {
	out := protocol.TagMergeInput{ProjectID: project}
	var err error
	out.From, err = RequiredString(args, "from")
	if err != nil {
		return out, err
	}
	out.To, err = RequiredString(args, "to")
	return out, err
}
