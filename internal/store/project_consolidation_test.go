package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	dbgen "github.com/jmeiracorbal/mnemo/v2/internal/db/generated"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func TestProjectConsolidationPreservesExecutionAndDurableIdentityAcrossRestart(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	source, destination, final := "source", "destination", "final"
	for _, project := range []string{source, destination, final} {
		if err := s.EnsureProject(ctx, project, project); err != nil { t.Fatal(err) }
	}
	identity, err := agents.NewIdentity(agents.AgentPi, source, "native-execution")
	if err != nil { t.Fatal(err) }
	directory := t.TempDir()
	sessionID, err := s.resolveMCPExecutionSession(ctx, identity, directory, "connection", 0)
	if err != nil { t.Fatal(err) }
	fact, err := protocol.NewEvent(protocol.EventWorkspaceFileChanged, source, identity.Execution, protocol.WorkspaceFileChangedPayload{Path: "file.go", Action: "modified"})
	if err != nil { t.Fatal(err) }
	if err := applyTestEvent(t, s, fact); err != nil { t.Fatal(err) }

	makeCommand := func(id string, input protocol.PromptCreateInput) json.RawMessage {
		t.Helper()
		req, err := protocol.NewRequest(protocol.OperationPromptCreate, id, input)
		if err != nil { t.Fatal(err) }
		raw, err := json.Marshal(req)
		if err != nil { t.Fatal(err) }
		return raw
	}
	first := makeCommand("before-merge", protocol.PromptCreateInput{ProjectID: source, SessionID: sessionID, Content: "before merge"})
	pending := makeCommand("pending-merge", protocol.PromptCreateInput{ProjectID: source, SessionID: sessionID, Content: "pending command"})
	before, err := applyTestCommand(s, "before-delivery", first)
	if err != nil { t.Fatal(err) }
	var response protocol.Response
	if err := json.Unmarshal(before, &response); err != nil || response.Error != nil {
		t.Fatalf("original command failed: %s (%v)", before, err)
	}

	for _, pair := range [][2]string{{source, destination}, {destination, final}} {
		if _, err := s.MergeProjects(ctx, pair[0], pair[1]); err != nil { t.Fatal(err) }
	}
	cfg := s.cfg
	if err := s.Close(); err != nil { t.Fatal(err) }
	reopened, err := New(cfg)
	if err != nil { t.Fatal(err) }
	defer func() { _ = reopened.Close() }()
	s = reopened
	for _, namespace := range []string{source, destination} {
		owner, err := s.q.GetProjectOwner(ctx, namespace)
		if err != nil || owner != final { t.Fatalf("unflattened relation %s: %q (%v)", namespace, owner, err) }
		if err := s.EnsureProject(ctx, namespace, namespace); err != nil { t.Fatal(err) }
		if project, err := s.GetProjectByID(ctx, namespace); err != nil || project != nil {
			t.Fatalf("retired project resurrected: %+v (%v)", project, err)
		}
	}
	resolved, err := s.resolveMCPExecutionSession(ctx, identity, directory, "connection", 0)
	if err != nil || resolved != sessionID { t.Fatalf("execution identity changed: %q (%v)", resolved, err) }
	binding, err := s.q.GetExecutionSessionID(ctx, dbgen.GetExecutionSessionIDParams{Project: source, ExecutionKey: identity.Execution})
	if err != nil || binding != sessionID { t.Fatalf("execution binding changed: %q (%v)", binding, err) }
	if problems, err := s.checkExecutionBindings(ctx); err != nil || len(problems.Problems) != 0 {
		t.Fatalf("valid consolidation reported invalid bindings: %+v (%v)", problems, err)
	}
	replay, err := applyTestCommand(s, "before-delivery", first)
	if err != nil || string(replay) != string(before) { t.Fatalf("original command outcome changed: %s (%v)", replay, err) }
	raw, err := applyTestCommand(s, "pending-delivery", pending)
	if err != nil { t.Fatal(err) }
	if err := json.Unmarshal(raw, &response); err != nil || response.Error != nil { t.Fatalf("pending command failed: %s (%v)", raw, err) }
	if err := applyTestEvent(t, s, fact); err != nil { t.Fatal(err) }
	another, err := protocol.NewEvent(protocol.EventGitCommitCreated, source, identity.Execution, protocol.GitCommitCreatedPayload{Hash: "commit", Message: "late event"})
	if err != nil { t.Fatal(err) }
	if err := applyTestEvent(t, s, another); err != nil { t.Fatal(err) }
	rows, err := s.SessionObservations(ctx, sessionID, 10)
	if err != nil || len(rows) != 2 { t.Fatalf("durable effect lost or duplicated: %+v (%v)", rows, err) }
	for _, row := range rows {
		if row.Project == nil || *row.Project != final { t.Fatalf("wrong observation owner: %+v", row) }
	}
	prompts, err := s.RecentPrompts(ctx, final, 10)
	if err != nil || len(prompts) != 2 { t.Fatalf("durable prompt effects changed: %+v (%v)", prompts, err) }
	var historicalProject, historicalExecution string
	if err := s.db.QueryRowContext(ctx, "SELECT project, execution_key FROM processed_events WHERE id = ?", fact.ID).Scan(&historicalProject, &historicalExecution); err != nil || historicalProject != source || historicalExecution != identity.Execution {
		t.Fatalf("historical identity rewritten: %s %s (%v)", historicalProject, historicalExecution, err)
	}
}

func TestProjectConsolidationRejectsAmbiguousTransportOwnership(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	left := newTestSession(t, s, "shared-instance", "left")
	right := newTestSession(t, s, "shared-instance", "right")
	var coded *protocol.Error
	if result, err := s.MergeProjects(ctx, "left", "right"); result != nil || !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
		t.Fatalf("ambiguous consolidation accepted: %+v (%v)", result, err)
	}
	for _, pair := range [][2]string{{left, "left"}, {right, "right"}} {
		session, err := s.GetSession(ctx, pair[0])
		if err != nil || session.Project != pair[1] { t.Fatalf("failed merge changed owner: %+v (%v)", session, err) }
	}
}

func TestProjectConsolidationRejectsOverlappingTopicIdentity(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	for _, project := range []string{"left", "right"} {
		id := newTestSession(t, s, project, project)
		if _, err := s.AddObservation(ctx, AddObservationParams{
			SessionID: id, Project: project, Type: "decision", Title: project,
			Content: project, TopicKey: "shared-topic", Scope: "project",
		}); err != nil {
			t.Fatal(err)
		}
	}
	var coded *protocol.Error
	if result, err := s.MergeProjects(ctx, "left", "right"); result != nil || !errors.As(err, &coded) || coded.Code != protocol.CodeConflict {
		t.Fatalf("ambiguous topic consolidation accepted: %+v (%v)", result, err)
	}
	for _, project := range []string{"left", "right"} {
		rows, err := s.RecentObservations(ctx, project, "project", 10)
		if err != nil || len(rows) != 1 || rows[0].Title != project {
			t.Fatalf("rejected merge changed memory: %+v (%v)", rows, err)
		}
	}
}
