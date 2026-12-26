package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/agentinit"
	"github.com/jmeiracorbal/mnemo/v2/internal/doctor"
)

func runDoctor() {
	opts, err := parseDoctorArgs(os.Args[2:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo doctor: %v\n", err)
		os.Exit(1)
	}
	report := doctor.BuildReport(toDoctorOptions(opts))
	if opts.Fix {
		var out io.Writer = os.Stdout
		var in io.Reader = os.Stdin
		if opts.JSON {
			out = os.Stderr
			in = nil
		}
		if err := fixDoctorReport(report, opts, in, out); err != nil {
			fmt.Fprintf(os.Stderr, "mnemo doctor --fix: %v\n", err)
			os.Exit(1)
		}
		report = doctor.BuildReport(toDoctorOptions(opts))
	}

	if opts.JSON {
		out, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "mnemo doctor: json: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(string(out))
	} else {
		printDoctorReport(report)
	}

	if report.Status == "error" {
		os.Exit(1)
	}
}

func parseDoctorArgs(args []string) (doctorOptions, error) {
	opts := doctorOptions{Agent: "all", Path: "."}
	for _, arg := range args {
		switch {
		case arg == "--json":
			opts.JSON = true
		case arg == "--fix":
			opts.Fix = true
		case strings.HasPrefix(arg, "--agent="):
			opts.Agent = strings.TrimSpace(arg[len("--agent="):])
		case strings.HasPrefix(arg, "--path="):
			opts.Path = arg[len("--path="):]
		case strings.HasPrefix(arg, "--home="):
			opts.Home = arg[len("--home="):]
		case strings.HasPrefix(arg, "--resolution="):
			opts.Resolution = arg[len("--resolution="):]
			if opts.Resolution == "" {
				return opts, fmt.Errorf("--resolution requires a JSON resolution")
			}
		case strings.HasPrefix(arg, "--data-dir="):
			opts.DataDir = arg[len("--data-dir="):]
		default:
			return opts, fmt.Errorf("unknown argument %q", arg)
		}
	}
	if opts.Agent == "" {
		opts.Agent = "all"
	}
	if opts.Path == "" {
		opts.Path = "."
	}
	if opts.Resolution != "" && !opts.Fix {
		return opts, fmt.Errorf("--resolution requires --fix")
	}
	return opts, nil
}

func toDoctorOptions(opts doctorOptions) doctor.Options {
	return doctor.Options{
		Agent:   opts.Agent,
		Path:    opts.Path,
		Home:    opts.Home,
		DataDir: opts.DataDir,
	}
}

func printDoctorReport(report doctor.Report) {
	fmt.Printf("mnemo doctor: %s (%d ok, %d warnings, %d errors)\n", report.Status, report.Summary.OK, report.Summary.Warnings, report.Summary.Errors)
	if report.ProjectRoot != "" {
		fmt.Printf("project: %s\n", report.ProjectRoot)
	}
	fmt.Println()
	for _, check := range report.Checks {
		marker := "✓"
		switch check.Status {
		case "warning":
			marker = "!"
		case "error":
			marker = "✗"
		}
		suffix := ""
		if check.Agent != "" {
			suffix += " [" + check.Agent + "]"
		}
		if check.Path != "" {
			suffix += " " + check.Path
		}
		fmt.Printf("%s %-8s %s%s\n", marker, check.Status, check.Message, suffix)
		if check.Fix != "" {
			fmt.Printf("           fix: %s\n", check.Fix)
		}
		if failures := check.DeliveryFailures; failures != nil {
			for _, failure := range failures.Details {
				fmt.Printf("           %s %s [%s]; operation %s; %s: %s (%s); attempts %d; first %s; last %s\n",
					failure.Kind, failure.DeliveryID, failure.Fingerprint, failure.Operation,
					failure.Classification, failure.Reason, failure.ErrorCode, failure.Attempts,
					failure.FirstSeenAt, failure.LastSeenAt)
				if failure.ProjectID != "" || failure.ExecutionKey != "" {
					fmt.Printf("           project %s; execution %s\n", failure.ProjectID, failure.ExecutionKey)
				}
			}
			if failures.Truncated {
				fmt.Printf("           showing %d of %d recorded failures; pending failures first\n", len(failures.Details), failures.Permanent+failures.Dependency+failures.Transient)
			}
		}
		for _, problem := range check.ExecutionBindings {
			fmt.Printf("           execution %s/%s; session %s; %s\n", problem.ProjectID, problem.ExecutionKey, problem.SessionID, problem.Reason)
			fmt.Printf("           orphan observations: %d; prompts: %d; tags: %d\n", problem.OrphanObservations, problem.OrphanPrompts, len(problem.OrphanTags))
		}
	}
}

// fixDoctorReport repairs every failing integration and restores the managed
// controller when its health check fails. Repairs are idempotent.
func fixDoctorReport(report doctor.Report, opts doctorOptions, in io.Reader, out io.Writer) error {
	home := opts.Home
	if home == "" {
		resolved, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("home: %w", err)
		}
		home = resolved
	}
	var agents []string
	legacy := map[string]bool{}
	controllerNeedsRepair := false
	repairBindings := opts.Resolution != ""
	deliveryAttention := false
	for _, check := range report.Checks {
		if check.ID == "durable_deliveries" {
			deliveryAttention = check.Status != "ok"
			continue
		}
		if check.ID == "execution_bindings" {
			repairBindings = repairBindings || (check.Status == "error" && check.Fix != "")
			continue
		}
		if check.ID == "controller" && check.Status != "ok" {
			controllerNeedsRepair = true
			continue
		}
		if check.Agent == "" || check.Status == "ok" {
			continue
		}
		if !slices.Contains(agents, check.Agent) {
			agents = append(agents, check.Agent)
		}
		if strings.HasPrefix(check.ID, "legacy_plugin.") {
			legacy[check.Agent] = true
		}
	}
	if controllerNeedsRepair && len(agents) == 0 {
		agent := opts.Agent
		if agent == "" {
			agent = "all"
		}
		agents = append(agents, agent)
	}
	if len(agents) == 0 && !repairBindings {
		if deliveryAttention {
			_, _ = fmt.Fprintln(out, "mnemo doctor --fix: no automatic delivery repair; inspect the reported causes; retained deliveries are processed by the controller")
		} else {
			_, _ = fmt.Fprintln(out, "mnemo doctor --fix: nothing to repair")
		}
		return nil
	}
	for _, agent := range agents {
		if legacy[agent] {
			removed, err := agentinit.RemoveLegacy(home, agent)
			for _, step := range removed {
				_, _ = fmt.Fprintf(out, "mnemo doctor --fix: ran %s\n", step)
			}
			if err != nil {
				return fmt.Errorf("%s: remove legacy plugin: %w", agent, err)
			}
		}
		refreshOpts, err := parseSetupRefreshArgs([]string{"--agent=" + agent, "--home=" + home}, os.UserHomeDir, exec.LookPath)
		if err != nil {
			return err
		}
		result, err := refreshSetup(refreshOpts)
		if err != nil {
			return fmt.Errorf("%s: setup refresh: %w", agent, err)
		}
		for _, path := range result.Updated {
			_, _ = fmt.Fprintf(out, "mnemo doctor --fix: updated %s\n", path)
		}
		if result.ControllerRestarted {
			_, _ = fmt.Fprintln(out, "mnemo doctor --fix: restarted controller service")
		}
	}
	if controllerNeedsRepair {
		// The initial diagnosis may have been unavailable before service repair.
		for _, check := range doctor.BuildReport(toDoctorOptions(opts)).Checks {
			if check.ID == "execution_bindings" {
				repairBindings = repairBindings || (check.Status == "error" && check.Fix != "")
			}
		}
	}
	if repairBindings {
		dataDir := opts.DataDir
		if dataDir == "" {
			dataDir = filepath.Join(home, ".mnemo")
		}
		if err := fixExecutionBindings(dataDir, opts.Resolution, in, out); err != nil {
			return err
		}
	}
	if len(agents) > 0 {
		_, _ = fmt.Fprintln(out, "mnemo doctor --fix: restart agent sessions to load the repaired configuration")
	}
	return nil
}
