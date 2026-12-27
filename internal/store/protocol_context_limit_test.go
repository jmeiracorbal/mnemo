package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestContextObservationLimit(t *testing.T) {
	memory, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	const project = "context-limit"
	// The standard fixture uses the configured default of 20 observations.
	// Seed more than the maximum to prove that a large limit is capped.
	for i := 0; i < 23; i++ {
		id := fmt.Sprintf("context-observation-%d", i)
		_, err := api.Create(ctx, id, protocol.ObservationCreateInput{
			ProjectID: project, Mode: protocol.CreateStrict, Type: "manual",
			Title: id, Content: id, Tags: []string{"context-test"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := api.CreatePrompt(ctx, "context-prompt", protocol.PromptCreateInput{
		ProjectID: project, SessionID: "mnemo-protocol-" + project, Content: "Keep this prompt",
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		limit, want int
	}{
		{"default", 0, 20},
		{"negative", -1, 20},
		{"custom", 3, 3},
		{"capped", 100, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := protocol.ContextBuildInput{ProjectID: project, Limit: tc.limit, Tags: []string{"context-test"}}
			got, err := api.Context(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			direct, err := memory.FormatContextOpts(ctx, project, "", store.ContextOptions{
				Limit: tc.limit, Tags: input.Tags,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got != direct {
				t.Fatal("controller context differs from direct store context")
			}
			if n := strings.Count(got, "- [manual] **"); n != tc.want {
				t.Fatalf("returned %d observations, want %d", n, tc.want)
			}
			if !strings.Contains(got, "### Recent Sessions") || !strings.Contains(got, "Keep this prompt") {
				t.Fatal("observation limit affected session or prompt sections")
			}
		})
	}
}
