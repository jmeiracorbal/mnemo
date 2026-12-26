package mcp

import (
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
)

var suggestTopicKey = store.SuggestTopicKey
var suggestTags = store.SuggestTags

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}
