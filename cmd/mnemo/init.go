package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/agentinit"
	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
)

// runInit activates mnemo for one or more agents in the current project.
func runInit() {
	agent := "claudecode"
	dir := "."
	projectRules := true

	for _, arg := range os.Args[2:] {
		switch {
		case strings.HasPrefix(arg, "--agent="):
			agent = arg[len("--agent="):]
		case strings.HasPrefix(arg, "--path="):
			dir = arg[len("--path="):]
		case arg == "--no-project-rules":
			projectRules = false
		}
	}

	abs, err := absPath(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo init: %v\n", err)
		os.Exit(1)
	}
	root, err := projectmarker.Root(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo init: %v\n", err)
		os.Exit(1)
	}

	if err := agentinit.EnsureMarkerIgnored(root); err != nil {
		fmt.Fprintf(os.Stderr, "mnemo init: Git exclusion: %v\n", err)
		os.Exit(1)
	}
	projectID, err := projectmarker.EnsureProjectID(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo init: project ID: %v\n", err)
		os.Exit(1)
	}
	agents, err := agentinit.ExpandAgents(agent)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo init: %v\n", err)
		os.Exit(1)
	}

	for _, a := range agents {
		if err := projectmarker.AddAgent(root, a); err != nil {
			fmt.Fprintf(os.Stderr, "mnemo init: %s: %v\n", a, err)
			os.Exit(1)
		}
		if projectRules {
			paths, err := agentinit.InstallProjectInstructions(root, a)
			if err != nil {
				fmt.Fprintf(os.Stderr, "mnemo init: %s project rules: %v\n", a, err)
				os.Exit(1)
			}
			for _, path := range paths {
				fmt.Printf("mnemo init: project rules updated %s\n", path)
			}
		}
		fmt.Printf("mnemo init: %s activated in %s\n", a, root)
	}
	fmt.Printf("mnemo init: project ID %s\n", projectID)
	if home, err := os.UserHomeDir(); err == nil {
		printSkillRecommendation(os.Stdout, home)
	}
}

func printSkillRecommendation(w io.Writer, home string) {
	if agentinit.GlobalSkillInstalled(home) {
		return
	}
	_, _ = fmt.Fprintln(w, "mnemo init: for a better agent experience, install the global mnemo-memory skill:")
	_, _ = fmt.Fprintln(w, "  npx skills add jmeiracorbal/mnemo --skill mnemo-memory --global")
}

// runMigrateProjects migrates a project from a legacy path-derived key to a
// UUID-based ID. Run once per project after upgrading to project-ID-based tracking.
//
// Steps:
//  1. Resolve the current project root.
//  2. Preserve an existing project ID; derive a UUID v5 only for legacy markers without one.
//  3. Compute what the legacy derived key would have been for this path.
//  4. Rekey existing observations/sessions from legacy key → UUID.
//  5. Register the project in the projects table.
//  6. Write the UUID to .mnemo.
func runMigrateProjects() {
	dir := "."
	for _, arg := range os.Args[2:] {
		if strings.HasPrefix(arg, "--path=") {
			dir = arg[len("--path="):]
		}
	}

	abs, err := absPath(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo migrate: %v\n", err)
		os.Exit(1)
	}
	root, err := projectmarker.Root(abs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo migrate: %v\n", err)
		os.Exit(1)
	}

	legacyRoot := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		legacyRoot = resolved
	}

	projectID, err := projectmarker.ProjectIDForMigration(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo migrate: project ID: %v\n", err)
		os.Exit(1)
	}
	legacyKey := deriveLegacyKey(legacyRoot)
	name := filepath.Base(root)

	api, err := loadMnemoClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo migrate: controller unavailable: %v\n", err)
		os.Exit(1)
	}
	result, err := api.MigrateProjectIdentity(context.Background(), uuid.NewString(), protocol.ProjectIdentityMigrateInput{
		LegacyKey: legacyKey, ProjectID: projectID, Name: name,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo migrate: %v\n", err)
		os.Exit(1)
	}

	if err := projectmarker.EnsureMarkerWithID(root, projectID); err != nil {
		fmt.Fprintf(os.Stderr, "mnemo migrate: write marker: %v\n", err)
		os.Exit(1)
	}

	if result.Migrated {
		fmt.Printf("migrated: %s -> %s (%d obs, %d sessions)\n",
			legacyKey, projectID, result.ObservationsUpdated, result.SessionsUpdated)
	} else {
		fmt.Printf("no legacy data found for %s, project registered as %s\n", legacyKey, projectID)
	}
}

// deriveLegacyKey computes what the path-derived project key would have been
// for the given absolute path under the old hook derivation logic:
//
//	realpath | sed "s|^$HOME/||; s|^/||" | tr '/' '-' | tr '[:upper:]' '[:lower:]'
func deriveLegacyKey(absPath string) string {
	home, _ := os.UserHomeDir()
	rel := absPath
	if home != "" && strings.HasPrefix(rel, home+"/") {
		rel = rel[len(home)+1:]
	} else if strings.HasPrefix(rel, "/") {
		rel = rel[1:]
	}
	return strings.ToLower(strings.ReplaceAll(rel, "/", "-"))
}

func absPath(dir string) (string, error) {
	return filepath.Abs(dir)
}
