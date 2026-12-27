package store_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestPublicTagMergeIsProjectScoped(t *testing.T) {
	memory, api, _ := newProtocolFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	type fixture struct {
		project, session string
		ref protocol.ResourceRef
	}
	var records []fixture
	for _, project := range []string{"local", "foreign"} {
		session, err := api.ResolveSession(ctx, project+"-session", protocol.SessionResolveInput{
			ProjectID: project, Directory: t.TempDir(), InstanceID: project+"-instance", PID: 123,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := memory.SetSessionTags(ctx, session, []string{"source-tag"}); err != nil {
			t.Fatal(err)
		}
		ref, err := api.Create(ctx, project+"-create", protocol.ObservationCreateInput{
			ProjectID: project, SessionID: session, Type: "manual",
			Title: project, Content: "Tagged memory", Tags: []string{"source-tag"},
		})
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, fixture{project, session, ref})
	}
	_, err := api.MergeTags(ctx, "unscoped-merge", protocol.TagMergeInput{From: "source-tag", To: "target-tag"})
	var coded *protocol.Error
	if !errors.As(err, &coded) || coded.Code != protocol.CodeInvalidRequest {
		t.Fatalf("unscoped mutation accepted: %v", err)
	}
	input := protocol.TagMergeInput{ProjectID: "local", From: "source-tag", To: "target-tag"}
	merged, err := api.MergeTags(ctx, "local-merge", input)
	if err != nil || merged.Observations != 1 || merged.Sessions != 1 {
		t.Fatalf("unexpected scoped merge: %+v (%v)", merged, err)
	}
	replayed, err := api.MergeTags(ctx, "local-merge", input)
	if err != nil || replayed != merged {
		t.Fatalf("durable replay changed result: %+v (%v)", replayed, err)
	}
	for _, record := range records {
		want := []string{"source-tag"}
		if record.project == "local" {
			want = []string{"target-tag"}
		}
		observation, err := api.Get(ctx, record.ref)
		if err != nil || !reflect.DeepEqual(observation.Tags, want) {
			t.Fatalf("observation %s: %+v (%v)", record.project, observation, err)
		}
		session, err := memory.GetSession(ctx, record.session)
		if err != nil || !reflect.DeepEqual(session.Tags, want) {
			t.Fatalf("session %s: %+v (%v)", record.project, session, err)
		}
	}
}
