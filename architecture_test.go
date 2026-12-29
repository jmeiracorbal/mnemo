package mnemo_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

const modulePath = "github.com/jmeiracorbal/mnemo/v2"

type listedPackage struct {
	ImportPath string
	Standard   bool
	Imports    []string
	Deps       []string
}

// TestComponentDependencies checks production package dependencies (including
// transitive imports), not test fixtures or the composition root. The Go tool
// supplies the actual dependency graph for the active build target.
func TestComponentDependencies(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "-json=ImportPath,Standard,Imports,Deps",
		"./internal/domain/...", "./protocol/...", "./internal/store/...",
		"./client/...", "./internal/events/...", "./internal/adapters/...",
		"./internal/sessionreaper/...")
	output, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("list production dependencies: %v: %s", err, exit.Stderr)
		}
		t.Fatalf("list production dependencies: %v", err)
	}

	packages := make(map[string]listedPackage)
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var p listedPackage
		if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("decode dependency graph: %v", err)
		}
		packages[p.ImportPath] = p
	}

	within := func(path, prefix string) bool {
		return path == prefix || strings.HasPrefix(path, prefix+"/")
	}
	internal := func(path string) string { return modulePath + "/internal/" + path }
	persistence := []string{internal("store"), internal("db"), modulePath + "/database", "modernc.org/sqlite"}
	transport := []string{"github.com/jmeiracorbal/go-events", "github.com/nats-io/nats.go", "github.com/nats-io/nats-server", "github.com/mark3labs/mcp-go"}
	integrations := []string{internal("adapters"), internal("agentinit"), internal("doctor"), internal("sessionreaper")}

	reject := func(t *testing.T, imports []string, forbidden ...string) {
		t.Helper()
		for _, dependency := range imports {
			for _, prefix := range forbidden {
				if within(dependency, prefix) {
					t.Errorf("forbidden dependency: %s", dependency)
					break
				}
			}
		}
	}

	// database/sql provides database access; database/sql/driver defines
	// interfaces also used by UUID values. A transitive dependency on the
	// latter is not database access. Prohibit direct imports of either by
	// restricted components, and prohibit the actual SQL package transitively.
	rejectSQLAccess := func(t *testing.T, p listedPackage) {
		t.Helper()
		reject(t, p.Imports, "database/sql")
		if slices.Contains(p.Deps, "database/sql") {
			t.Error("forbidden transitive SQL access: database/sql")
		}
	}

	// Do not allow a deleted or renamed boundary to silently pass the test.
	for _, root := range []string{
		internal("domain"), modulePath + "/protocol", internal("store"),
		modulePath + "/client", internal("events"), internal("adapters/agents"),
		internal("adapters/mcp"), internal("adapters/native"), internal("adapters/toolargs"),
		internal("adapters/mapping"), internal("sessionreaper"),
	} {
		if _, ok := packages[root]; !ok {
			t.Fatalf("missing architecture boundary: %s", root)
		}
	}

	for path, p := range packages {
		switch {
		case within(path, internal("domain")):
			t.Run(path, func(t *testing.T) {
				rejectSQLAccess(t, p)
				for _, dependency := range p.Deps {
					if !packages[dependency].Standard && !within(dependency, internal("domain")) {
						t.Errorf("domain depends on non-standard package: %s", dependency)
					}
				}
			})
		case within(path, modulePath+"/protocol"):
			t.Run(path, func(t *testing.T) {
				rejectSQLAccess(t, p)
				for _, dependency := range p.Deps {
					if !packages[dependency].Standard &&
						!within(dependency, internal("domain")) &&
						!within(dependency, modulePath+"/protocol") &&
						!within(dependency, "github.com/google/uuid") {
						t.Errorf("protocol depends on non-contract package: %s", dependency)
					}
				}
			})
		case within(path, internal("store")):
			t.Run(path, func(t *testing.T) {
				reject(t, p.Deps, integrations...)
				reject(t, p.Deps, transport...)
				reject(t, p.Deps, internal("events"), modulePath+"/client", internal("procstate"))
			})
		case within(path, internal("events")), within(path, modulePath+"/client"):
			t.Run(path, func(t *testing.T) {
				reject(t, p.Deps, integrations...)
				reject(t, p.Deps, persistence...)
				rejectSQLAccess(t, p)
				reject(t, p.Deps, "github.com/mark3labs/mcp-go")
				if within(path, internal("events")) {
					reject(t, p.Deps, modulePath+"/client")
				} else {
					// The client uses the Mnemo transport boundary, not broker APIs.
					reject(t, p.Imports, transport...)
				}
			})
		case within(path, internal("sessionreaper")):
			t.Run(path, func(t *testing.T) {
				// The detector consumes contracts only. The composition root
				// injects the client and process-liveness implementation.
				rejectSQLAccess(t, p)
				for _, dependency := range p.Imports {
					if !packages[dependency].Standard &&
						!within(dependency, modulePath+"/protocol") &&
						!within(dependency, internal("sessionreaper")) {
						t.Errorf("session reaper directly imports non-contract package: %s", dependency)
					}
				}
				for _, dependency := range p.Deps {
					if !packages[dependency].Standard &&
						!within(dependency, modulePath+"/protocol") &&
						!within(dependency, internal("domain")) &&
						!within(dependency, internal("sessionreaper")) &&
						!within(dependency, "github.com/google/uuid") {
						t.Errorf("session reaper depends on non-contract package: %s", dependency)
					}
				}
			})
		case within(path, internal("adapters")):
			t.Run(path, func(t *testing.T) {
				// Input adapters can invoke the public client and existing
				// doctor diagnostics, but never implement storage or broker
				// operations themselves.
				reject(t, p.Deps, internal("store"), internal("sessionreaper"))
				reject(t, p.Imports, persistence...)
				reject(t, p.Imports, "database/sql")
				reject(t, p.Imports, internal("events"), "github.com/jmeiracorbal/go-events", "github.com/nats-io/nats.go", "github.com/nats-io/nats-server")
				if !within(path, internal("adapters/mcp")) {
					reject(t, p.Deps, "github.com/mark3labs/mcp-go")
				}
				if within(path, internal("adapters/toolargs")) {
					reject(t, p.Deps, persistence...)
					rejectSQLAccess(t, p)
					reject(t, p.Deps, internal("agentinit"), internal("doctor"), internal("adapters/agents"), internal("adapters/mapping"), internal("adapters/mcp"), internal("adapters/native"), internal("events"), modulePath+"/client")
					reject(t, p.Deps, transport...)
				}
			})
		}
	}
}
