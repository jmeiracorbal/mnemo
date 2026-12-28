package mcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/mark3labs/mcp-go/server"
)

type scopedMutationBackend struct {
	MemoryBackend
	calls int
	project string
}

func (*scopedMutationBackend) CheckProjectOwnership(_ context.Context, input protocol.ProjectOwnershipCheckInput) error {
	if input.ProjectID == "local" && (input.ReferenceProjectID == "local" || input.ReferenceProjectID == "retired") {
		return nil
	}
	return &protocol.Error{Code: protocol.CodeProjectMismatch, Message: "foreign project"}
}

func (b *scopedMutationBackend) Update(_ context.Context, _ string, input protocol.ObservationUpdateInput) (protocol.Observation, error) {
	b.calls++
	b.project = input.Ref.ProjectID
	return protocol.Observation{Ref: input.Ref}, nil
}

func (b *scopedMutationBackend) Delete(_ context.Context, _ string, ref protocol.ResourceRef) error {
	b.calls++
	b.project = ref.ProjectID
	return nil
}

func (b *scopedMutationBackend) MergeTags(_ context.Context, _ string, input protocol.TagMergeInput) (protocol.TagMergeOutput, error) {
	b.calls++
	b.project = input.ProjectID
	return protocol.TagMergeOutput{CanonicalTo: input.To}, nil
}

func TestMCPMutationsRequireValidatedProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mnemo"), []byte(`{"id":"local"}`), 0600); err != nil {
		t.Fatal(err)
	}
	uninitialized := t.TempDir()
	for _, tool := range []struct {
		name string
		handler func(MemoryBackend) server.ToolHandlerFunc
	}{
		{"mem_update", handleUpdate},
		{"mem_delete", handleDelete},
		{"mem_merge_tags", handleMergeTags},
	} {
		t.Run(tool.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, project, directory, ref string
				wantError bool
			}{
				{"missing-project", "", dir, "local", true},
				{"missing-directory", "local", "", "local", true},
				{"missing-marker", "local", uninitialized, "local", true},
				{"wrong-marker", "other", dir, "other", true},
				{"foreign-reference", "local", dir, "other", tool.name != "mem_merge_tags"},
				{"valid", "local", dir, "local", false},
				{"consolidated-reference", "local", dir, "retired", false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					backend := &scopedMutationBackend{}
					args := map[string]any{
						"project": tc.project, "directory": tc.directory,
						"ref": "mnemo://" + tc.ref + "/observations/obs-1",
						"title": "Updated", "from": "old-tag", "to": "new-tag",
					}
					result, err := tool.handler(backend)(context.Background(), makeProtocolToolRequest(t, tool.name, args))
					if err != nil || result == nil || result.IsError != tc.wantError {
						t.Fatalf("unexpected result: %+v (%v)", result, err)
					}
					if tc.wantError {
						if backend.calls != 0 {
							t.Fatal("invalid workspace reached mutation backend")
						}
					} else {
						wantProject := tc.ref
						if tool.name == "mem_merge_tags" {
							wantProject = tc.project
						}
						if backend.calls != 1 || backend.project != wantProject {
							t.Fatalf("mutation escaped validated project: %+v", backend)
						}
					}
				})
			}
		})
	}
}
