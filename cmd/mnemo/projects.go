package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/client"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

type projectsListOptions struct {
	SortBy      string
	Desc        bool
	JSON        bool
	Empty       bool
	UnusedSince time.Time
}

type projectsListReport struct {
	Total    int                    `json:"total"`
	Projects []protocol.ProjectSummary `json:"projects"`
}

type projectMutationMode struct {
	DryRun bool
	Yes    bool
	JSON   bool
}

type projectSelectionOptions struct {
	protocol.ProjectSelector
	projectMutationMode
}

type projectsMergeOptions struct {
	projectMutationMode
	From       string
	To         string
	AutoByPath bool
}

type projectsRenameOptions struct {
	projectSelectionOptions
	Name string
}

type projectsMergeReport struct {
	DryRun  bool                       `json:"dry_run"`
	Total   int                        `json:"total"`
	Plans   []protocol.ProjectMergePlan   `json:"plans,omitempty"`
	Results []protocol.ProjectMergeOutput `json:"results,omitempty"`
}

type projectsRenameReport struct {
	DryRun bool                       `json:"dry_run"`
	Plan   *protocol.ProjectRenamePlan   `json:"plan,omitempty"`
	Result *protocol.ProjectRenameOutput `json:"result,omitempty"`
}

func runProjectsList(ctx context.Context, out io.Writer, args []string) error {
	opts, err := parseProjectsListArgs(args, time.Now)
	if err != nil {
		return err
	}
	api, err := loadMnemoClient()
	if err != nil {
		return fmt.Errorf("controller unavailable: %w", err)
	}
	all, err := api.ListProjects(ctx)
	if err != nil {
		return err
	}
	projects := filterProjectsList(all, opts)
	sortProjectsList(projects, opts)
	if opts.JSON {
		return printProjectsListJSONTo(out, projects)
	}
	printProjectsListTo(out, projects)
	return nil
}

func runProjectsMerge(ctx context.Context, out io.Writer, args []string) error {
	opts, err := parseProjectsMergeArgs(args)
	if err != nil {
		return err
	}
	api, err := loadMnemoClient()
	if err != nil {
		return fmt.Errorf("controller unavailable: %w", err)
	}
	plans, err := buildProjectsMergePlans(ctx, api, opts)
	if err != nil {
		return err
	}
	if opts.DryRun {
		if opts.JSON {
			return printProjectsMergeJSONTo(out, projectsMergeReport{DryRun: true, Total: len(plans), Plans: plans})
		}
		printProjectsMergePlans(out, plans)
		return nil
	}
	results, err := applyProjectsMergePlans(ctx, api, plans)
	if err != nil {
		if len(results) > 0 {
			return errors.Join(err, printProjectsMergeApplyOutput(out, opts.JSON, results))
		}
		return err
	}
	return printProjectsMergeApplyOutput(out, opts.JSON, results)
}

func runProjectsRename(ctx context.Context, out io.Writer, args []string) error {
	opts, err := parseProjectsRenameArgs(args)
	if err != nil {
		return err
	}
	api, err := loadMnemoClient()
	if err != nil {
		return fmt.Errorf("controller unavailable: %w", err)
	}
	input := protocol.ProjectRenameInput{Selector: opts.ProjectSelector, Name: opts.Name}
	if opts.DryRun {
		plan, err := api.PlanProjectRename(ctx, input)
		if err != nil {
			return err
		}
		return printProjectsRenameDryRunOutput(out, opts.JSON, plan)
	}
	result, err := api.RenameProject(ctx, uuid.NewString(), input)
	if err != nil {
		return err
	}
	return printProjectsRenameApplyOutput(out, opts.JSON, result)
}

func parseProjectsListArgs(args []string, now func() time.Time) (projectsListOptions, error) {
	opts := projectsListOptions{SortBy: "last-seen", Desc: true}
	for _, arg := range args {
		switch {
		case arg == "--json":
			opts.JSON = true
		case arg == "--empty":
			opts.Empty = true
		case arg == "--asc":
			opts.Desc = false
		case arg == "--desc":
			opts.Desc = true
		case strings.HasPrefix(arg, "--sort="):
			sortBy, err := normalizeProjectsSort(arg[len("--sort="):])
			if err != nil {
				return opts, err
			}
			opts.SortBy = sortBy
		case strings.HasPrefix(arg, "--unused-since="):
			cutoff, err := parseUnusedSince(arg[len("--unused-since="):], now())
			if err != nil {
				return opts, err
			}
			opts.UnusedSince = cutoff
		default:
			return opts, fmt.Errorf("unknown argument %q", arg)
		}
	}
	return opts, nil
}

// parseProjectMutationArgs implements the shared explicit approval and flag
// contract. Each administrative operation declares only its own inputs.
func parseProjectMutationArgs(args []string, mode *projectMutationMode, values map[string]*string, switches map[string]*bool) error {
	flags := map[string]*bool{
		"--dry-run": &mode.DryRun,
		"--yes":     &mode.Yes,
		"--json":    &mode.JSON,
	}
	for name, target := range switches {
		flags[name] = target
	}
	seen := make(map[string]bool)
	for _, arg := range args {
		name, value, hasValue := strings.Cut(arg, "=")
		if seen[name] {
			return fmt.Errorf("duplicate %s", name)
		}
		seen[name] = true
		if target, ok := flags[name]; ok && !hasValue {
			*target = true
			continue
		}
		if target, ok := values[name]; ok && hasValue {
			*target = strings.TrimSpace(value)
			if *target == "" {
				return fmt.Errorf("%s must not be empty", name)
			}
			continue
		}
		return fmt.Errorf("unknown argument %q", arg)
	}
	if mode.DryRun == mode.Yes {
		return fmt.Errorf("select exactly one of --dry-run or --yes")
	}
	return nil
}

func (opts *projectSelectionOptions) parse(args []string, values map[string]*string) error {
	if values == nil {
		values = make(map[string]*string)
	}
	values["--id"] = &opts.ID
	values["--path"] = &opts.Path
	if err := parseProjectMutationArgs(args, &opts.projectMutationMode, values, nil); err != nil {
		return err
	}
	return opts.ProjectSelector.Validate()
}

func parseProjectsMergeArgs(args []string) (projectsMergeOptions, error) {
	var opts projectsMergeOptions
	if err := parseProjectMutationArgs(args, &opts.projectMutationMode,
		map[string]*string{"--from": &opts.From, "--to": &opts.To},
		map[string]*bool{"--auto-by-path": &opts.AutoByPath}); err != nil {
		return opts, err
	}
	if opts.AutoByPath {
		if opts.From != "" || opts.To != "" {
			return opts, fmt.Errorf("--auto-by-path cannot be combined with --from or --to")
		}
		return opts, nil
	}
	if opts.From == "" || opts.To == "" {
		return opts, fmt.Errorf("explicit merge requires --from and --to")
	}
	return opts, nil
}

func parseProjectsRenameArgs(args []string) (projectsRenameOptions, error) {
	var opts projectsRenameOptions
	if err := opts.parse(args, map[string]*string{"--name": &opts.Name}); err != nil {
		return opts, err
	}
	if opts.Name == "" {
		return opts, fmt.Errorf("--name is required")
	}
	return opts, nil
}

func normalizeProjectsSort(value string) (string, error) {
	switch strings.TrimSpace(value) {
	case "id", "name", "observations", "last-seen":
		return strings.TrimSpace(value), nil
	case "last_seen", "lastSeen":
		return "last-seen", nil
	default:
		return "", fmt.Errorf("unsupported sort %q — valid: id | name | observations | last-seen", value)
	}
}

func parseUnusedSince(value string, now time.Time) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("--unused-since requires a duration or date")
	}
	if strings.HasSuffix(value, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(value, "d"))
		if err != nil || days < 0 {
			return time.Time{}, fmt.Errorf("invalid --unused-since %q", value)
		}
		return now.Add(-time.Duration(days) * 24 * time.Hour), nil
	}
	if duration, err := time.ParseDuration(value); err == nil {
		if duration < 0 {
			return time.Time{}, fmt.Errorf("invalid --unused-since %q", value)
		}
		return now.Add(-duration), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid --unused-since %q", value)
}

func buildProjectsMergePlans(ctx context.Context, api *client.Client, opts projectsMergeOptions) ([]protocol.ProjectMergePlan, error) {
	if !opts.AutoByPath {
		plan, err := api.PlanProjectMerge(ctx, protocol.ProjectPairInput{From: opts.From, To: opts.To})
		if err != nil { return nil, err }
		return []protocol.ProjectMergePlan{plan}, nil
	}
	projects, err := api.ListProjects(ctx)
	if err != nil { return nil, err }
	pairings := autoMergePairings(projects)
	var plans []protocol.ProjectMergePlan
	for _, pair := range pairings {
		plan, err := api.PlanProjectMerge(ctx, protocol.ProjectPairInput{From: pair[0], To: pair[1]})
		if err != nil { return nil, err }
		plans = append(plans, plan)
	}
	return plans, nil
}

// autoMergePairings groups projects by directory and returns [source, destination] pairs
// for projects that share a path. UUID projects and more-active projects are preferred
// as destinations.
func autoMergePairings(projects []protocol.ProjectSummary) [][2]string {
	groups := make(map[string][]protocol.ProjectSummary)
	for _, project := range projects {
		directory := normalizedProjectDirectory(project.Directory)
		if directory == "" {
			continue
		}
		groups[directory] = append(groups[directory], project)
	}
	directories := make([]string, 0, len(groups))
	for directory, group := range groups {
		if len(group) > 1 {
			directories = append(directories, directory)
		}
	}
	sort.Strings(directories)

	var pairings [][2]string
	for _, directory := range directories {
		group := groups[directory]
		sort.SliceStable(group, func(i, j int) bool {
			return preferProjectMergeDestination(group[i], group[j])
		})
		destination := group[0]
		for _, source := range group[1:] {
			pairings = append(pairings, [2]string{source.ID, destination.ID})
		}
	}
	return pairings
}

func applyProjectsMergePlans(ctx context.Context, api *client.Client, plans []protocol.ProjectMergePlan) ([]protocol.ProjectMergeOutput, error) {
	results := make([]protocol.ProjectMergeOutput, 0, len(plans))
	for _, plan := range plans {
		result, err := api.MergeProjects(ctx, uuid.NewString(), protocol.ProjectPairInput{
			From: plan.From.ID, To: plan.To.ID,
		})
		if err != nil {
			return results, fmt.Errorf("%s -> %s: %w", plan.From.ID, plan.To.ID, err)
		}
		results = append(results, result)
	}
	return results, nil
}

func filterProjectsList(projects []protocol.ProjectSummary, opts projectsListOptions) []protocol.ProjectSummary {
	filtered := projects[:0]
	for _, project := range projects {
		if opts.Empty && (project.ObservationCount != 0 || project.PromptCount != 0) {
			continue
		}
		if !opts.UnusedSince.IsZero() && !projectUnusedSince(project, opts.UnusedSince) {
			continue
		}
		filtered = append(filtered, project)
	}
	return filtered
}

func normalizedProjectDirectory(directory string) string {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return ""
	}
	return filepath.Clean(directory)
}

func preferProjectMergeDestination(a, b protocol.ProjectSummary) bool {
	aUUID := isUUIDProjectID(a.ID)
	bUUID := isUUIDProjectID(b.ID)
	if aUUID != bUUID {
		return aUUID
	}
	aActivity := projectActivityTotal(a)
	bActivity := projectActivityTotal(b)
	if aActivity != bActivity {
		return aActivity > bActivity
	}
	lastSeen := compareLastSeen(a.LastSeenAt, b.LastSeenAt)
	if lastSeen != 0 {
		return lastSeen > 0
	}
	return a.ID < b.ID
}

func projectActivityTotal(project protocol.ProjectSummary) int {
	return project.ObservationCount + project.SessionCount + project.PromptCount
}

func isUUIDProjectID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
				return false
			}
		}
	}
	return true
}

func projectUnusedSince(project protocol.ProjectSummary, cutoff time.Time) bool {
	if strings.TrimSpace(project.LastSeenAt) == "" {
		return true
	}
	lastSeen, err := parseProjectTime(project.LastSeenAt)
	if err != nil {
		return project.LastSeenAt < cutoff.Format("2006-01-02 15:04:05")
	}
	return lastSeen.Before(cutoff)
}

func sortProjectsList(projects []protocol.ProjectSummary, opts projectsListOptions) {
	sort.SliceStable(projects, func(i, j int) bool {
		cmp := compareProjects(projects[i], projects[j], opts.SortBy)
		if cmp == 0 {
			return projects[i].ID < projects[j].ID
		}
		if opts.Desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

func compareProjects(a, b protocol.ProjectSummary, sortBy string) int {
	switch sortBy {
	case "id":
		return strings.Compare(a.ID, b.ID)
	case "name":
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	case "observations":
		return compareInt(a.ObservationCount, b.ObservationCount)
	case "last-seen":
		return compareLastSeen(a.LastSeenAt, b.LastSeenAt)
	default:
		return 0
	}
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func compareLastSeen(a, b string) int {
	if strings.TrimSpace(a) == "" && strings.TrimSpace(b) == "" {
		return 0
	}
	if strings.TrimSpace(a) == "" {
		return -1
	}
	if strings.TrimSpace(b) == "" {
		return 1
	}
	at, aerr := parseProjectTime(a)
	bt, berr := parseProjectTime(b)
	if aerr == nil && berr == nil {
		switch {
		case at.Before(bt):
			return -1
		case at.After(bt):
			return 1
		default:
			return 0
		}
	}
	return strings.Compare(a, b)
}

func parseProjectTime(value string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid project timestamp %q", value)
}

func printProjectsListJSONTo(out io.Writer, projects []protocol.ProjectSummary) error {
	data, err := json.MarshalIndent(projectsListReport{Total: len(projects), Projects: projects}, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

func printProjectsMergeJSONTo(out io.Writer, report projectsMergeReport) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

func printProjectsRenameJSONTo(out io.Writer, report projectsRenameReport) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

func printProjectsMergeApplyOutput(out io.Writer, jsonOutput bool, results []protocol.ProjectMergeOutput) error {
	if jsonOutput {
		return printProjectsMergeJSONTo(out, projectsMergeReport{DryRun: false, Total: len(results), Results: results})
	}
	printProjectsMergeResults(out, results)
	return nil
}

func printProjectsRenameDryRunOutput(out io.Writer, jsonOutput bool, plan protocol.ProjectRenamePlan) error {
	if jsonOutput {
		return printProjectsRenameJSONTo(out, projectsRenameReport{DryRun: true, Plan: &plan})
	}
	printProjectsRenamePlan(out, plan)
	return nil
}

func printProjectsRenameApplyOutput(out io.Writer, jsonOutput bool, result protocol.ProjectRenameOutput) error {
	if jsonOutput {
		return printProjectsRenameJSONTo(out, projectsRenameReport{DryRun: false, Result: &result})
	}
	printProjectsRenameResult(out, result)
	return nil
}

func printProjectsListTo(out io.Writer, projects []protocol.ProjectSummary) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tName/Path\tObservations\tSessions\tPrompts\tLast Seen")
	for _, project := range projects {
		lastSeen := project.LastSeenAt
		if strings.TrimSpace(lastSeen) == "" {
			lastSeen = "never"
		}
		nameOrPath := projectDisplayName(project)
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%s\n",
			projectsTableCell(project.ID),
			projectsTableCell(nameOrPath),
			project.ObservationCount,
			project.SessionCount,
			project.PromptCount,
			projectsTableCell(lastSeen),
		)
	}
	_ = w.Flush()
}

func projectDisplayName(project protocol.ProjectSummary) string {
	if strings.TrimSpace(project.Name) != "" && project.Name != project.ID {
		return project.Name
	}
	if strings.TrimSpace(project.Directory) != "" {
		return project.Directory
	}
	return project.Name
}

func printProjectsMergePlans(out io.Writer, plans []protocol.ProjectMergePlan) {
	if len(plans) == 0 {
		_, _ = fmt.Fprintln(out, "No project merge candidates found.")
		return
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "From\tTo\tObservations\tSessions\tPrompts")
	for _, plan := range plans {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\n",
			projectsTableCell(plan.From.ID),
			projectsTableCell(plan.To.ID),
			plan.Observations,
			plan.Sessions,
			plan.Prompts,
		)
	}
	_, _ = fmt.Fprintln(w, "\nDry run only. Re-run with --yes to apply.")
	_ = w.Flush()
}

func printProjectsRenamePlan(out io.Writer, plan protocol.ProjectRenamePlan) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tCurrent Name\tNew Name\tSelector\tChange")
	_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s=%s\t%s\n",
		projectsTableCell(plan.Project.ID),
		projectsTableCell(plan.Project.Name),
		projectsTableCell(plan.NewName),
		projectsTableCell(plan.Selector),
		projectsTableCell(plan.SelectorValue),
		projectRenameChangeCell(plan.WillChange),
	)
	_, _ = fmt.Fprintln(w, "\nDry run only. Re-run with --yes to apply.")
	_ = w.Flush()
}

func printProjectsRenameResult(out io.Writer, result protocol.ProjectRenameOutput) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tOld Name\tNew Name\tChanged")
	_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n",
		projectsTableCell(result.Plan.Project.ID),
		projectsTableCell(result.Plan.Project.Name),
		projectsTableCell(result.Plan.NewName),
		projectRenameChangeCell(result.Renamed),
	)
	_ = w.Flush()
}

func printProjectsMergeResults(out io.Writer, results []protocol.ProjectMergeOutput) {
	if len(results) == 0 {
		_, _ = fmt.Fprintln(out, "No project merge candidates found.")
		return
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "From\tTo\tObservations\tSessions\tPrompts\tSource Project")
	for _, result := range results {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%s\n",
			projectsTableCell(result.Plan.From.ID),
			projectsTableCell(result.Plan.To.ID),
			result.ObservationsUpdated,
			result.SessionsUpdated,
			result.PromptsUpdated,
			projectMergeDeletedCell(result.SourceProjectDeleted),
		)
	}
	_ = w.Flush()
}

func projectMergeDeletedCell(deleted bool) string {
	if deleted {
		return "deleted"
	}
	return "-"
}

func projectRenameChangeCell(changed bool) string {
	if changed {
		return "yes"
	}
	return "no"
}

func projectsTableCell(value string) string {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return ""
	}
	return strings.Join(fields, " ")
}
