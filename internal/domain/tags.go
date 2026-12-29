package domain

import "strings"

var tagAliases = map[string]string{
	"authentication": "auth",
	"authorization":  "auth",
	"database":       "db",
	"databases":      "db",
	"configuration":  "config",
	"configurations": "config",
	"deployment":     "deploy",
	"deployments":    "deploy",
	"testing":        "test",
	"tests":          "test",
	"errors":         "error",
	"panics":         "panic",
	"sessions":       "session",
	"memories":       "memory",
	"migrations":     "migration",
	"caching":        "cache",
	"caches":         "cache",
	"performances":   "performance",
	"securities":     "security",
	"refactoring":    "refactor",
	"syncing":        "sync",
	"bugs":           "bug",
	"fixes":          "bug",
	"fix":            "bug",
	"apis":           "api",
	"configs":        "config",
	"incidents":      "incident",
	"patterns":       "pattern",
	"decisions":      "decision",
}

var blockedTags = map[string]bool{
	"topic":   true,
	"general": true,
	"other":   true,
	"misc":    true,
	"stuff":   true,
	"thing":   true,
	"things":  true,
	"item":    true,
	"items":   true,
	"note":    true,
	"notes":   true,
	"update":  true,
	"change":  true,
}

const (
	MaxTagsPerObservation = 10
	MaxTagsPerSession     = 5
)

func IsBlockedTag(tag string) bool {
	return blockedTags[tag]
}

func NormalizeTagBase(s string) string {
	v := strings.TrimSpace(strings.ToLower(s))
	if v == "" {
		return ""
	}
	v = nonAlnumRe.ReplaceAllString(v, "-")
	v = strings.Trim(v, "-")
	if len(v) < 2 {
		return ""
	}
	if len(v) > 50 {
		v = v[:50]
	}
	return v
}

func NormalizeTag(s string) string {
	v := NormalizeTagBase(s)
	if v == "" {
		return ""
	}
	if canonical, ok := tagAliases[v]; ok {
		return canonical
	}
	return v
}

func NormalizeTagList(raw []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, r := range raw {
		if n := NormalizeTag(r); n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}
