package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestPublicOperationCatalogIsUniqueAndClosed(t *testing.T) {
	specs := Operations()
	if len(specs) != 46 {
		t.Fatalf("catalog operations = %d, want 46", len(specs))
	}
	seen := map[Operation]bool{}
	for _, spec := range specs {
		if seen[spec.Name] {
			t.Fatalf("duplicated public operation: %q", spec.Name)
		}
		seen[spec.Name] = true
		found, ok := spec.Name.Spec()
		if !ok || found != spec {
			t.Fatalf("invalid operation metadata for %q", spec.Name)
		}
		if spec.Kind != KindQuery && spec.Kind != KindCommand && spec.Kind != KindEvent {
			t.Fatalf("unknown delivery semantics for %q", spec.Name)
		}
		if spec.Kind == KindCommand && !spec.RequiresPayload {
			t.Fatalf("command %q does not require explicit payload", spec.Name)
		}
	}
	if _, ok := Operation("get_observation").Spec(); ok {
		t.Fatal("internal controller action exposed as public operation")
	}
	// Callers must not be able to mutate the normative catalog.
	specs[0].Name = "tampered"
	if other := Operations()[0].Name; other != OperationHealth {
		t.Fatalf("caller modified public operation catalog: %q", other)
	}
}

func TestPublicOperationMutationIdentity(t *testing.T) {
	for _, spec := range Operations() {
		if spec.Kind == KindEvent {
			req := Request{Version: Version, Operation: spec.Name, RequestID: "r-1", Payload: []byte("{}")}
			var coded *Error
			if !errors.As(req.Validate(), &coded) || coded.Code != CodeInvalidRequest {
				t.Fatalf("event %s incorrectly accepted in RPC envelope", spec.Name)
			}
			continue
		}
		req := Request{Version: Version, Operation: spec.Name}
		if spec.RequiresPayload {
			req.Payload = []byte("{}")
		}
		if spec.Kind == KindCommand {
			var coded *Error
			if !errors.As(req.Validate(), &coded) || coded.Code != CodeInvalidRequest {
				t.Fatalf("command %s accepted without stable request_id", spec.Name)
			}
			req.RequestID = "r-1"
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("valid catalog request %s rejected: %v", spec.Name, err)
		}
	}
}

func TestSessionCloseInputRequiresCompleteObservedOwnership(t *testing.T) {
	pid, invalidPID := 42, 0
	token := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name string
		input SessionCloseInput
		valid bool
	}{
		{"ordinary", SessionCloseInput{InstanceID: "instance"}, true},
		{"guarded", SessionCloseInput{InstanceID: "instance", ExpectedPID: &pid, ObservedTokens: []string{token}}, true},
		{"missing instance", SessionCloseInput{}, false},
		{"missing tokens", SessionCloseInput{InstanceID: "instance", ExpectedPID: &pid}, false},
		{"missing PID", SessionCloseInput{InstanceID: "instance", ObservedTokens: []string{token}}, false},
		{"unknown PID", SessionCloseInput{InstanceID: "instance", ExpectedPID: &invalidPID, ObservedTokens: []string{token}}, false},
		{"invalid token", SessionCloseInput{InstanceID: "instance", ExpectedPID: &pid, ObservedTokens: []string{"bad"}}, false},
		{"duplicate token", SessionCloseInput{InstanceID: "instance", ExpectedPID: &pid, ObservedTokens: []string{token, token}}, false},
		{"noncanonical token", SessionCloseInput{InstanceID: "instance", ExpectedPID: &pid, ObservedTokens: []string{strings.ToUpper(token)}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.input.Validate()
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var coded *Error
			if !errors.As(err, &coded) || coded.Code != CodeInvalidRequest {
				t.Fatalf("incomplete closure accepted: %v", err)
			}
		})
	}
}
