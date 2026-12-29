// Package domain contains pure Mnemo rules independent of persistence and adapters.
package domain

import "strings"

// Suggestions contains metadata derived exclusively from public text.
type Suggestions struct {
	TopicKey string
	Tags     []string
}

// Suggest validates and redacts every input before classification or token
// extraction. Redaction markers themselves are not suggestion keywords.
func Suggest(typ, title, content string) (Suggestions, error) {
	for _, value := range []*string{&typ, &title, &content} {
		public, err := RedactText(*value)
		if err != nil {
			return Suggestions{}, err
		}
		*value = strings.TrimSpace(strings.ReplaceAll(public, privateRedaction, " "))
	}
	family := inferTopicFamily(typ, title, content)
	return Suggestions{
		TopicKey: suggestTopicKey(family, title, content),
		Tags:     suggestTags(family, typ, title, content),
	}, nil
}

func suggestTopicKey(family, title, content string) string {
	segment := normalizeTopicSegment(title)

	if segment == "" {
		words := strings.Fields(strings.ToLower(content))
		if len(words) > 8 {
			words = words[:8]
		}
		segment = normalizeTopicSegment(strings.Join(words, " "))
	}

	if segment == "" {
		segment = "general"
	}

	if strings.HasPrefix(segment, family+"-") {
		segment = strings.TrimPrefix(segment, family+"-")
	}
	if segment == "" || segment == family {
		segment = "general"
	}

	return family + "/" + segment
}

func suggestTags(family, typ, title, content string) []string {
	seen := make(map[string]bool)
	var tags []string

	if family != "" && !IsBlockedTag(family) {
		seen[family] = true
		tags = append(tags, family)
	}

	if normTyp := NormalizeTag(typ); normTyp != "" && !IsBlockedTag(normTyp) && !seen[normTyp] {
		tags = append(tags, normTyp)
		seen[normTyp] = true
	}

	text := strings.ToLower(title + " " + content)
	tokens := make(map[string]struct{})
	for _, tok := range strings.FieldsFunc(text, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) {
		tokens[tok] = struct{}{}
	}
	candidates := []string{
		"auth", "authentication", "authorization",
		"database", "sql", "sqlite", "postgres", "mysql",
		"api", "rest", "http", "grpc",
		"test", "testing",
		"cache", "redis",
		"config", "configuration",
		"deploy", "deployment", "ci",
		"security", "crypto",
		"performance", "latency",
		"refactor",
		"migration",
		"sync",
		"session",
		"memory",
		"error", "panic",
	}
	for _, kw := range candidates {
		if _, ok := tokens[kw]; !ok {
			continue
		}
		norm := NormalizeTag(kw)
		if norm == "" || IsBlockedTag(norm) || seen[norm] {
			continue
		}
		tags = append(tags, norm)
		seen[norm] = true
		if len(tags) >= 5 {
			break
		}
	}
	return tags
}

func inferTopicFamily(typ, title, content string) string {
	t := strings.TrimSpace(strings.ToLower(typ))
	switch t {
	case "architecture", "design", "adr", "refactor":
		return "architecture"
	case "bug", "bugfix", "fix", "incident", "hotfix":
		return "bug"
	case "decision":
		return "decision"
	case "pattern", "convention", "guideline":
		return "pattern"
	case "config", "setup", "infra", "infrastructure", "ci":
		return "config"
	case "discovery", "investigation", "root_cause", "root-cause":
		return "discovery"
	case "learning", "learn":
		return "learning"
	case "session_summary":
		return "session"
	}

	text := strings.ToLower(title + " " + content)
	if hasAny(text, "bug", "fix", "panic", "error", "crash", "regression", "incident", "hotfix") {
		return "bug"
	}
	if hasAny(text, "architecture", "design", "adr", "boundary", "hexagonal", "refactor") {
		return "architecture"
	}
	if hasAny(text, "decision", "tradeoff", "chose", "choose", "decide") {
		return "decision"
	}
	if hasAny(text, "pattern", "convention", "naming", "guideline") {
		return "pattern"
	}
	if hasAny(text, "config", "setup", "environment", "env", "docker", "pipeline") {
		return "config"
	}
	if hasAny(text, "discovery", "investigate", "investigation", "found", "root cause") {
		return "discovery"
	}
	if hasAny(text, "learned", "learning") {
		return "learning"
	}

	if t != "" && t != "manual" {
		return normalizeTopicSegment(t)
	}

	return "topic"
}

func hasAny(text string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}
