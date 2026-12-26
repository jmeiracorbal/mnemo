package doctor

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/agentinit"
	dbmigrate "github.com/jmeiracorbal/mnemo/v2/internal/db/migrate"
	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
)

type Options struct {
	Agent   string
	Path    string
	Home    string
	DataDir string
}

type Report struct {
	Status      string  `json:"status"`
	ProjectRoot string  `json:"project_root"`
	Agent       string  `json:"agent"`
	Summary     Summary `json:"summary"`
	Checks      []Check `json:"checks"`
}

type Summary struct {
	Total    int `json:"total"`
	OK       int `json:"ok"`
	Warnings int `json:"warnings"`
	Errors   int `json:"errors"`
}

type Check struct {
	ID       string            `json:"id"`
	Status   string            `json:"status"`
	Severity string            `json:"severity"`
	Message  string            `json:"message"`
	Agent    string            `json:"agent,omitempty"`
	Path     string            `json:"path,omitempty"`
	Details  map[string]string `json:"details,omitempty"`
	// Fix is the command that repairs a failing check.
	Fix string `json:"fix,omitempty"`
	ExecutionBindings []protocol.ExecutionBindingProblem `json:"execution_bindings,omitempty"`
	DeliveryFailures *protocol.DeliveryFailuresCheckOutput `json:"delivery_failures,omitempty"`
}

// BuildReport assembles the mnemo integration diagnostic report.
func BuildReport(opts Options) Report {
	report := Report{Status: "ok", Agent: opts.Agent}
	absPath, err := filepath.Abs(opts.Path)
	if err != nil {
		report.addCheck(errorCheck("project_path", "resolve project path: "+err.Error(), opts.Path))
	} else {
		report.ProjectRoot, err = projectmarker.Root(absPath)
		if err != nil {
			report.addCheck(errorCheck("project_path", err.Error(), absPath))
		} else {
			report.addCheck(okCheck("project_path", "project path resolved", report.ProjectRoot))
			report.addCheck(checkProjectMarker(report.ProjectRoot))
		}
	}

	home := opts.Home
	if home == "" {
		resolved, err := os.UserHomeDir()
		if err != nil {
			report.addCheck(errorCheck("home", "resolve home directory: "+err.Error(), ""))
		} else {
			home = resolved
			report.addCheck(okCheck("home", "home directory resolved", home))
		}
	} else {
		report.addCheck(okCheck("home", "home directory override provided", home))
	}

	report.addCheck(checkBinaryOnPath())

	if home != "" && report.ProjectRoot != "" {
		report.addCheck(toCheck(agentinit.CheckCompetingMemory(report.ProjectRoot, home)))
	}

	if home != "" {
		agents, err := agentinit.ExpandAgents(opts.Agent)
		if err != nil {
			report.addCheck(errorCheck("agent", err.Error(), opts.Agent))
		} else {
			for _, agent := range agents {
				// Without an explicit agent, report only the agents installed
				// on this machine, as setup does.
				if opts.Agent == "all" && !agentinit.Detected(home, agent) {
					continue
				}
				checks := []agentinit.Check{
					agentinit.CheckInstructions(home, agent),
					agentinit.CheckMCP(home, agent),
					agentinit.CheckRuntime(home, agent),
					agentinit.CheckSkills(home, agent),
					agentinit.CheckLegacy(home, agent),
				}
				for _, check := range checks {
					if check.ID == "" {
						continue
					}
					if check.Status != "ok" && check.Fix == "" {
						check.Fix = "mnemo doctor --fix --agent=" + agent
					}
					report.addCheck(toCheck(check))
				}
			}
		}
	}

	if opts.DataDir == "" && home != "" {
		opts.DataDir = filepath.Join(home, ".mnemo")
	}
	if opts.DataDir != "" {
		report.addCheck(checkStoreReadOnly(opts.DataDir))
		if isManagedControllerDataDir(home, opts.DataDir) {
			health := checkControllerHealth(opts.DataDir, opts.Agent)
			report.addCheck(health)
			if health.Status == "ok" {
				report.addCheck(checkExecutionBindings(opts.DataDir, opts.Agent))
				report.addCheck(checkDeliveryFailures(opts.DataDir))
			}
		}
	}

	report.finalize()
	return report
}

func (r *Report) addCheck(check Check) {
	r.Checks = append(r.Checks, check)
}

func (r *Report) finalize() {
	for _, check := range r.Checks {
		r.Summary.Total++
		switch check.Status {
		case "ok":
			r.Summary.OK++
		case "warning":
			r.Summary.Warnings++
		case "error":
			r.Summary.Errors++
		}
	}
	if r.Summary.Errors > 0 {
		r.Status = "error"
	} else if r.Summary.Warnings > 0 {
		r.Status = "warning"
	} else {
		r.Status = "ok"
	}
}

func toCheck(c agentinit.Check) Check {
	return Check{
		ID:       c.ID,
		Status:   c.Status,
		Severity: c.Severity,
		Message:  c.Message,
		Agent:    c.Agent,
		Path:     c.Path,
		Details:  c.Details,
		Fix:      c.Fix,
	}
}

func okCheck(id, message, path string) Check {
	return Check{ID: id, Status: "ok", Severity: "info", Message: message, Path: path}
}

func warningCheck(id, message, path string) Check {
	return Check{ID: id, Status: "warning", Severity: "warning", Message: message, Path: path}
}

func errorCheck(id, message, path string) Check {
	return Check{ID: id, Status: "error", Severity: "error", Message: message, Path: path}
}

func checkProjectMarker(root string) Check {
	path := filepath.Join(root, projectmarker.Name)
	marker, err := projectmarker.Read(root)
	if errors.Is(err, projectmarker.ErrNotInitialized) {
		return warningCheck("project_marker", ".mnemo not found; run mnemo init to activate this project", path)
	}
	if err != nil {
		return errorCheck("project_marker", err.Error(), path)
	}
	return Check{
		ID: "project_marker", Status: "ok", Severity: "info", Message: ".mnemo marker is valid", Path: path,
		Details: map[string]string{"id": marker.ID, "agents": strings.Join(marker.Agents, ",")},
	}
}

func checkBinaryOnPath() Check {
	path, err := exec.LookPath("mnemo")
	if err != nil {
		return warningCheck("binary_path", "mnemo binary is not available on PATH; plugin integrations may fail", "")
	}
	return okCheck("binary_path", "mnemo binary found on PATH", path)
}

func checkStoreReadOnly(dataDir string) Check {
	status, err := dbmigrate.CheckDataDir(dataDir)
	if err != nil {
		return errorCheck("store", err.Error(), dbmigrate.DBPath(dataDir))
	}
	details := map[string]string{
		"state":           string(status.State),
		"current_version": status.CurrentVersion,
		"latest_version":  status.LatestVersion,
	}
	switch status.State {
	case dbmigrate.StateMissing:
		return Check{ID: "store", Status: "warning", Severity: "warning", Message: status.Message, Path: status.DBPath, Details: details}
	case dbmigrate.StateUpToDate:
		return Check{ID: "store", Status: "ok", Severity: "info", Message: "memory database schema is up to date", Path: status.DBPath, Details: details}
	case dbmigrate.StatePending:
		details["pending"] = strings.TrimSpace(strings.Join(pendingVersions(status.Pending), ","))
		return Check{ID: "store", Status: "warning", Severity: "warning", Message: status.Message, Path: status.DBPath, Details: details}
	default:
		return Check{ID: "store", Status: "error", Severity: "error", Message: status.Message, Path: status.DBPath, Details: details}
	}
}

func checkControllerHealth(dataDir, agent string) Check {
	configPath := filepath.Join(dataDir, "config.toml")
	if _, err := events.LoadConfig(dataDir); err != nil {
		check := errorCheck("controller", "load controller configuration: "+err.Error(), configPath)
		check.Fix = controllerHealthFix(agent)
		return check
	}

	cfg, err := events.LoadActiveConfig(dataDir)
	if err != nil {
		check := errorCheck("controller", "Mnemo controller is unavailable: "+err.Error(), configPath)
		check.Fix = controllerHealthFix(agent)
		return check
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := events.CheckHealth(ctx, cfg); err != nil {
		check := errorCheck("controller", "Mnemo controller is unavailable: "+err.Error(), cfg.URL())
		check.Fix = controllerHealthFix(agent)
		return check
	}
	return okCheck("controller", "Mnemo controller and JetStream are reachable", cfg.URL())
}

func controllerHealthFix(agent string) string {
	if agent == "" || agent == "all" {
		return "mnemo doctor --fix"
	}
	return "mnemo doctor --fix --agent=" + agent
}

func isManagedControllerDataDir(home, dataDir string) bool {
	actualHome, err := os.UserHomeDir()
	if err != nil || filepath.Clean(home) != filepath.Clean(actualHome) {
		return false
	}
	managedDataDir, err := filepath.Abs(filepath.Join(actualHome, ".mnemo"))
	if err != nil {
		return false
	}
	configuredDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return false
	}
	return filepath.Clean(managedDataDir) == filepath.Clean(configuredDataDir)
}

func pendingVersions(pending []dbmigrate.Migration) []string {
	versions := make([]string, 0, len(pending))
	for _, migration := range pending {
		versions = append(versions, migration.Version)
	}
	return versions
}
