package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

type projectPruneOptions struct {
	Selector protocol.ProjectSelector
	DryRun   bool
	Yes      bool
	JSON     bool
}

func parseProjectPruneArgs(args []string) (projectPruneOptions, error) {
	var opts projectPruneOptions
	for _, arg := range args {
		switch {
		case arg == "--dry-run":
			opts.DryRun = true
		case arg == "--yes":
			opts.Yes = true
		case arg == "--json":
			opts.JSON = true
		case strings.HasPrefix(arg, "--id="):
			if opts.Selector.ID != "" {
				return opts, fmt.Errorf("duplicate --id")
			}
			opts.Selector.ID = strings.TrimSpace(arg[len("--id="):])
			if opts.Selector.ID == "" {
				return opts, fmt.Errorf("--id must not be empty")
			}
		case strings.HasPrefix(arg, "--path="):
			if opts.Selector.Path != "" {
				return opts, fmt.Errorf("duplicate --path")
			}
			opts.Selector.Path = strings.TrimSpace(arg[len("--path="):])
			if opts.Selector.Path == "" {
				return opts, fmt.Errorf("--path must not be empty")
			}
		default:
			return opts, fmt.Errorf("unknown argument %q", arg)
		}
	}
	if opts.DryRun == opts.Yes {
		return opts, fmt.Errorf("select exactly one of --dry-run or --yes")
	}
	return opts, (protocol.ProjectPrunePlanInput{Selector: opts.Selector}).Validate()
}

func runProjectsPrune() {
	if err := executeProjectsPrune(os.Args[3:]); err != nil {
		fmt.Fprintf(os.Stderr, "mnemo projects prune: %v\n", err)
		os.Exit(1)
	}
}

func executeProjectsPrune(args []string) error {
	opts, err := parseProjectPruneArgs(args)
	if err != nil {
		return err
	}
	api, err := loadMnemoClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	plan, err := api.PlanProjectPrune(ctx, protocol.ProjectPrunePlanInput{Selector: opts.Selector})
	if err != nil {
		return err
	}
	if !opts.JSON {
		if _, err := fmt.Printf("Project: %s (%s)\nNamespaces: %s\nSessions: %d (%d open)\nExecutions: %d\nObservations: %d\nPrompts: %d\n",
			plan.Project.Name, plan.Project.ID, strings.Join(plan.Namespaces, ", "),
			plan.Sessions, plan.OpenSessions, plan.Executions, plan.Observations, plan.Prompts); err != nil {
			return err
		}
	}
	if opts.DryRun {
		if opts.JSON {
			return json.NewEncoder(os.Stdout).Encode(plan)
		}
		return nil
	}
	result, err := api.PruneProject(ctx, uuid.NewString(), protocol.ProjectPruneInput{
		ProjectID: plan.Project.ID, PlanToken: plan.PlanToken,
	})
	if err != nil {
		return err
	}
	if opts.JSON {
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	_, err = fmt.Fprintln(os.Stdout, "Project pruned.")
	return err
}
