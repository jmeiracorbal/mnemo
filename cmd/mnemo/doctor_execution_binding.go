package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

func fixExecutionBindings(dataDir, resolution string, in io.Reader, out io.Writer) error {
	api, err := client.New(dataDir)
	if err != nil {
		return err
	}
	apply := func(input protocol.ExecutionBindingsRepairInput) error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, err := api.RepairExecutionBindings(ctx, uuid.NewString(), input)
		if err != nil {
			return fmt.Errorf("resolve execution binding: %w", err)
		}
		_, err = fmt.Fprintf(out, "mnemo doctor --fix: repaired %d execution bindings; retired %d; observations affected %d; prompts affected %d; remaining %d\n",
			result.Repaired, result.Retired, result.Observations, result.Prompts, result.Remaining)
		return err
	}
	if resolution != "" {
		var input protocol.ExecutionBindingsRepairInput
		decoder := json.NewDecoder(strings.NewReader(resolution))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			return fmt.Errorf("invalid --resolution: %w", err)
		}
		if input.Action != "integrate" && input.Action != "delete" {
			return fmt.Errorf("--resolution must explicitly select integrate or delete")
		}
		return apply(input)
	}
	if err := apply(protocol.ExecutionBindingsRepairInput{}); err != nil {
		return err
	}
	// JSON and noninteractive callers can inspect the refreshed report and
	// submit an explicitly confirmed --resolution. Never choose for them.
	if in == nil {
		return nil
	}
	reader := bufio.NewReader(in)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		checked, err := api.CheckExecutionBindings(ctx)
		cancel()
		if err != nil {
			return err
		}
		if len(checked.Problems) == 0 {
			return nil
		}
		problem := checked.Problems[0]
		input, err := promptExecutionResolution(reader, out, problem)
		if err != nil {
			return err
		}
		if input.Action == "" {
			return nil
		}
		if err := apply(input); err != nil {
			return err
		}
	}
}

// A blank choice, EOF, or cancellation never authorizes a destructive action.
func promptExecutionResolution(in *bufio.Reader, out io.Writer, problem protocol.ExecutionBindingProblem) (protocol.ExecutionBindingsRepairInput, error) {
	var input protocol.ExecutionBindingsRepairInput
	_, err := fmt.Fprintf(out, "\nInconsistent execution %s/%s\nSession: %s (%s)\nOrphan observations: %d; prompts: %d; tags: %d\n",
		problem.ProjectID, problem.ExecutionKey, problem.SessionID, problem.Reason,
		problem.OrphanObservations, problem.OrphanPrompts, len(problem.OrphanTags))
	if err != nil {
		return input, err
	}
	if !problem.OrphanSession {
		if _, err := fmt.Fprintln(out, "The referenced session and its existing memories will be preserved."); err != nil {
			return input, err
		}
	}
	if _, err := fmt.Fprintln(out, "1. Integrate with an eligible session\n2. Delete invalid association, delete proven orphaned children and retire the execution (discard its pending and future events)\n3. Cancel"); err != nil {
		return input, err
	}
	read := func(label string) (string, error) {
		if _, err := fmt.Fprint(out, label); err != nil {
			return "", err
		}
		line, err := in.ReadString('\n')
		if err == io.EOF {
			return "", nil
		}
		return strings.TrimSpace(line), err
	}
	choice, err := read("Selection [3]: ")
	if err != nil {
		return input, err
	}
	input.ProjectID, input.ExecutionKey, input.PlanToken = problem.ProjectID, problem.ExecutionKey, problem.PlanToken
	switch choice {
	case "1":
		if len(problem.IntegrationTargets) == 0 {
			return protocol.ExecutionBindingsRepairInput{}, fmt.Errorf("no eligible session; choose delete or cancel")
		}
		for i, target := range problem.IntegrationTargets {
			if _, err := fmt.Fprintf(out, "%d. %s\n", i+1, target); err != nil {
				return protocol.ExecutionBindingsRepairInput{}, err
			}
		}
		target, err := read("Target session number: ")
		if err != nil {
			return protocol.ExecutionBindingsRepairInput{}, err
		}
		n, err := strconv.Atoi(target)
		if err != nil || n < 1 || n > len(problem.IntegrationTargets) {
			return protocol.ExecutionBindingsRepairInput{}, fmt.Errorf("select an eligible target session")
		}
		input.Action, input.TargetSessionID = "integrate", problem.IntegrationTargets[n-1]
	case "2":
		confirm, err := read("Type DELETE to confirm retirement and event discard: ")
		if err != nil {
			return protocol.ExecutionBindingsRepairInput{}, err
		}
		if confirm != "DELETE" {
			return protocol.ExecutionBindingsRepairInput{}, nil
		}
		input.Action = "delete"
	case "", "3":
		return protocol.ExecutionBindingsRepairInput{}, nil
	default:
		return protocol.ExecutionBindingsRepairInput{}, fmt.Errorf("select 1, 2 or 3")
	}
	return input, nil
}
