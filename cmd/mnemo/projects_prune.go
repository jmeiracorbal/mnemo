package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func runProjectsPrune(ctx context.Context, out io.Writer, args []string) error {
	var opts projectSelectionOptions
	if err := opts.parse(args, nil); err != nil {
		return err
	}
	api, err := loadMnemoClient()
	if err != nil {
		return fmt.Errorf("controller unavailable: %w", err)
	}
	plan, err := api.PlanProjectPrune(ctx, protocol.ProjectPrunePlanInput{Selector: opts.ProjectSelector})
	if err != nil {
		return err
	}
	if !opts.JSON {
		if _, err := fmt.Fprintf(out, "Project: %s (%s)\nNamespaces: %s\nSessions: %d (%d open)\nExecutions: %d\nObservations: %d\nPrompts: %d\n",
			plan.Project.Name, plan.Project.ID, strings.Join(plan.Namespaces, ", "),
			plan.Sessions, plan.OpenSessions, plan.Executions, plan.Observations, plan.Prompts); err != nil {
			return err
		}
	}
	if opts.DryRun {
		if opts.JSON {
			return json.NewEncoder(out).Encode(plan)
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
		return json.NewEncoder(out).Encode(result)
	}
	_, err = fmt.Fprintln(out, "Project pruned.")
	return err
}
