package domain

import (
	"regexp"
	"strings"
)

var learningHeaderPattern = regexp.MustCompile(
	`(?im)^#{2,3}\s+(?:Aprendizajes(?:\s+Clave)?|Key\s+Learnings?|Learnings?):?\s*$`,
)

const (
	minLearningLength = 20
	minLearningWords  = 4
)

// ExtractLearnings parses structured learning items from text.
func ExtractLearnings(text string) []string {
	matches := learningHeaderPattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}

	sectionText := text[matches[len(matches)-1][1]:]
	if nextHeader := regexp.MustCompile(`\n#{1,3} `).FindStringIndex(sectionText); nextHeader != nil {
		sectionText = sectionText[:nextHeader[0]]
	}
	var learnings []string
	items := regexp.MustCompile(`(?m)^\s*(?:\d+[.)]|[-*])\s+(.+)`).FindAllStringSubmatch(sectionText, -1)
	for _, item := range items {
		cleaned := cleanMarkdown(item[1])
		if len(cleaned) >= minLearningLength && len(strings.Fields(cleaned)) >= minLearningWords {
			learnings = append(learnings, cleaned)
		}
	}
	return learnings
}

func cleanMarkdown(text string) string {
	text = regexp.MustCompile(`\*\*([^*]+)\*\*`).ReplaceAllString(text, "$1")
	text = regexp.MustCompile("`([^`]+)`").ReplaceAllString(text, "$1")
	text = regexp.MustCompile(`\*([^*]+)\*`).ReplaceAllString(text, "$1")
	return strings.TrimSpace(strings.Join(strings.Fields(text), " "))
}
