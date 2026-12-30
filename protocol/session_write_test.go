package protocol

import (
	"errors"
	"testing"
)

func TestSessionWriteContract(t *testing.T) {
	session := SessionResolveInput{ProjectID: "project", Directory: "/workspace", AgentID: "opencode", NativeID: "native"}
	observation := ObservationCreateInput{ProjectID: "project", Type: "decision", Title: "Title", Content: "Content"}
	prompt := PromptCreateInput{ProjectID: "project", Content: "Prompt"}
	passive := CapturePassiveInput{ProjectID: "project", Content: "Learning"}
	valid := SessionWriteInput{Session: session, Observation: &observation}
	for _, tc := range []struct {
		name string
		mutate func(*SessionWriteInput)
		code ErrorCode
	}{
		{"observation", func(*SessionWriteInput) {}, ""},
		{"prompt", func(in *SessionWriteInput) { in.Observation = nil; in.Prompt = &prompt }, ""},
		{"passive", func(in *SessionWriteInput) { in.Observation = nil; in.Passive = &passive }, ""},
		{"transport only", func(in *SessionWriteInput) { in.Session.AgentID = ""; in.Session.NativeID = ""; in.Session.InstanceID = "connection" }, ""},
		{"both identities", func(in *SessionWriteInput) { in.Session.InstanceID = "connection"; in.Session.PID = 42 }, ""},
		{"no mutation", func(in *SessionWriteInput) { in.Observation = nil }, CodeInvalidRequest},
		{"two mutations", func(in *SessionWriteInput) { in.Prompt = &prompt }, CodeInvalidRequest},
		{"no identity", func(in *SessionWriteInput) { in.Session.AgentID = ""; in.Session.NativeID = "" }, CodeInvalidRequest},
		{"partial native identity", func(in *SessionWriteInput) { in.Session.NativeID = ""; in.Session.InstanceID = "connection" }, CodeInvalidRequest},
		{"blank native identity", func(in *SessionWriteInput) { in.Session.NativeID = " "; in.Session.InstanceID = "connection" }, CodeInvalidRequest},
		{"PID without transport", func(in *SessionWriteInput) { in.Session.PID = 42 }, CodeInvalidRequest},
		{"missing directory", func(in *SessionWriteInput) { in.Session.Directory = "" }, CodeInvalidRequest},
		{"foreign project", func(in *SessionWriteInput) { copy := observation; copy.ProjectID = "other"; in.Observation = &copy }, CodeProjectMismatch},
		{"observation session ID", func(in *SessionWriteInput) { copy := observation; copy.SessionID = "caller-selected"; in.Observation = &copy }, CodeInvalidRequest},
		{"prompt session ID", func(in *SessionWriteInput) { copy := prompt; copy.SessionID = "caller-selected"; in.Observation = nil; in.Prompt = &copy }, CodeInvalidRequest},
		{"passive session ID", func(in *SessionWriteInput) { copy := passive; copy.SessionID = "caller-selected"; in.Observation = nil; in.Passive = &copy }, CodeInvalidRequest},
		{"invalid observation", func(in *SessionWriteInput) { copy := observation; copy.Content = ""; in.Observation = &copy }, CodeInvalidRequest},
		{"invalid prompt", func(in *SessionWriteInput) { copy := prompt; copy.Content = " "; in.Observation = nil; in.Prompt = &copy }, CodeInvalidRequest},
		{"invalid passive", func(in *SessionWriteInput) { copy := passive; copy.Content = ""; in.Observation = nil; in.Passive = &copy }, CodeInvalidRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := valid
			tc.mutate(&input)
			err := input.Validate()
			if tc.code == "" {
				if err != nil { t.Fatal(err) }
				return
			}
			var coded *Error
			if !errors.As(err, &coded) || coded.Code != tc.code {
				t.Fatalf("validation = %v, want %s", err, tc.code)
			}
		})
	}
}

func TestSessionWriteValidatesMatchingResult(t *testing.T) {
	input := SessionWriteInput{
		Session: SessionResolveInput{ProjectID: "project", Directory: "/workspace", InstanceID: "connection"},
		Observation: &ObservationCreateInput{ProjectID: "project", Type: "note", Title: "Title", Content: "Content"},
	}
	ref, err := NewObservationRef("project", "memory")
	if err != nil { t.Fatal(err) }
	valid := SessionWriteOutput{Observation: &ObservationCreateOutput{Ref: ref}}
	if err := valid.ValidateFor(input); err != nil { t.Fatal(err) }
	foreign, err := NewObservationRef("other", "memory")
	if err != nil { t.Fatal(err) }
	for _, output := range []SessionWriteOutput{
		{},
		{Prompt: &PromptCreateOutput{Created: true}},
		{Observation: valid.Observation, Passive: &CapturePassiveOutput{}},
		{Observation: &ObservationCreateOutput{Ref: foreign}},
	} {
		if err := output.ValidateFor(input); err == nil {
			t.Fatalf("accepted mismatched output: %+v", output)
		}
	}
}
