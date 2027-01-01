package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/spf13/cobra"
)

type observationListBackend interface {
	ListObservations(context.Context, protocol.ObservationListInput) (protocol.ObservationListOutput, error)
	ListExtensionSchemas(context.Context) ([]protocol.ExtensionSchema, error)
	ListProjects(context.Context) ([]protocol.ProjectSummary, error)
}

type listFilterCondition struct {
	operator protocol.FilterOperator
	values   []string
}

type listFilterSpec struct {
	namespace, field string
	version          int64
	conditions       []listFilterCondition
}

// listFilterFlag groups ordinary flags by extension. Repeating --extension
// starts another filter, so different fields can be combined without a DSL.
type listFilterFlag struct {
	name   string
	groups *[]listFilterSpec
}

func (f listFilterFlag) String() string { return "" }
func (f listFilterFlag) Type() string   { return "string" }

func (f listFilterFlag) Set(value string) error {
	if f.name == "extension" {
		if value == "" {
			return fmt.Errorf("extension must not be empty")
		}
		*f.groups = append(*f.groups, listFilterSpec{namespace: value})
		return nil
	}
	groups := *f.groups
	if len(groups) == 0 {
		return fmt.Errorf("--%s requires a preceding --extension", f.name)
	}
	group := &groups[len(groups)-1]
	switch f.name {
	case "field":
		if group.field != "" || value == "" {
			return fmt.Errorf("provide one nonempty field per extension filter")
		}
		group.field = value
	case "version":
		version, err := strconv.ParseInt(value, 10, 64)
		if err != nil || version < 1 || group.version != 0 {
			return fmt.Errorf("provide one positive version per extension filter")
		}
		group.version = version
	case "value":
		for i := range group.conditions {
			if group.conditions[i].operator == protocol.FilterEqual || group.conditions[i].operator == protocol.FilterIn {
				group.conditions[i].operator = protocol.FilterIn
				group.conditions[i].values = append(group.conditions[i].values, value)
				return nil
			}
		}
		group.conditions = append(group.conditions, listFilterCondition{protocol.FilterEqual, []string{value}})
	case "min", "max", "greater-than", "less-than":
		operators := map[string]protocol.FilterOperator{
			"min": protocol.FilterGreaterEqual, "max": protocol.FilterLessEqual,
			"greater-than": protocol.FilterGreater, "less-than": protocol.FilterLess,
		}
		operator := operators[f.name]
		for _, condition := range group.conditions {
			if condition.operator == operator {
				return fmt.Errorf("--%s may only appear once per extension filter", f.name)
			}
		}
		group.conditions = append(group.conditions, listFilterCondition{operator, []string{value}})
	default:
		return fmt.Errorf("unknown filter flag %q", f.name)
	}
	return nil
}

func indexedListFields(schemas []protocol.ExtensionSchema, namespace string, version int64) map[string]protocol.ExtensionField {
	fields := map[string]protocol.ExtensionField{}
	for _, schema := range schemas {
		if schema.Namespace != namespace || (version != 0 && schema.Version != version) {
			continue
		}
		for name, field := range schema.Fields {
			if field.Indexed {
				fields[name] = field
			}
		}
	}
	return fields
}

func listNamespaces(schemas []protocol.ExtensionSchema) []string {
	set := map[string]bool{}
	for _, schema := range schemas {
		if len(indexedListFields([]protocol.ExtensionSchema{schema}, schema.Namespace, schema.Version)) != 0 {
			set[schema.Namespace] = true
		}
	}
	out := make([]string, 0, len(set))
	for namespace := range set {
		out = append(out, namespace)
	}
	sort.Strings(out)
	return out
}

func listVersions(schemas []protocol.ExtensionSchema, namespace string) []string {
	var versions []int64
	for _, schema := range schemas {
		if schema.Namespace == namespace && len(indexedListFields([]protocol.ExtensionSchema{schema}, namespace, schema.Version)) != 0 {
			versions = append(versions, schema.Version)
		}
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })
	out := make([]string, 0, len(versions))
	for _, version := range versions {
		out = append(out, strconv.FormatInt(version, 10))
	}
	return out
}

func listFieldNames(schemas []protocol.ExtensionSchema, namespace string, version int64) []string {
	fields := indexedListFields(schemas, namespace, version)
	out := make([]string, 0, len(fields))
	for name := range fields {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func listOrderable(kind protocol.FieldKind) bool {
	return kind == protocol.FieldInteger || kind == protocol.FieldNumber || kind == protocol.FieldString
}

func listScalar(field protocol.ExtensionField, value string) (json.RawMessage, error) {
	var raw json.RawMessage
	switch field.Kind {
	case protocol.FieldString, protocol.FieldReference:
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		raw = encoded
	default:
		raw = json.RawMessage(value)
	}
	return field.Normalize(raw)
}

func buildListFilters(schemas []protocol.ExtensionSchema, groups []listFilterSpec, project string) ([]protocol.ExtensionFilter, error) {
	var filters []protocol.ExtensionFilter
	for _, group := range groups {
		_, field, err := protocol.ResolveExtensionFilter(schemas, protocol.ExtensionFilter{
			Namespace: group.namespace, Version: group.version, Field: group.field,
		})
		if err != nil {
			return nil, err
		}
		if len(group.conditions) == 0 {
			return nil, fmt.Errorf("provide a value or comparison for %s.%s", group.namespace, group.field)
		}
		if field.Kind == protocol.FieldReference && project == "" {
			return nil, fmt.Errorf("reference filters require --project")
		}
		for _, condition := range group.conditions {
			if condition.operator != protocol.FilterEqual && condition.operator != protocol.FilterIn && !listOrderable(field.Kind) {
				return nil, fmt.Errorf("%s does not support ordered comparisons", group.field)
			}
			filter := protocol.ExtensionFilter{
				Namespace: group.namespace, Version: group.version, Field: group.field, Operator: condition.operator,
			}
			for _, value := range condition.values {
				raw, err := listScalar(field, value)
				if err != nil {
					return nil, fmt.Errorf("%s.%s: %w", group.namespace, group.field, err)
				}
				if condition.operator == protocol.FilterIn {
					filter.Values = append(filter.Values, raw)
				} else {
					filter.Value = raw
				}
			}
			filters = append(filters, filter)
		}
	}
	return filters, nil
}

func observationListCommand() *cobra.Command {
	return newObservationListCommand(func() (observationListBackend, error) {
		return loadMnemoClient()
	}, listTerminal)
}

func listTerminal(cmd *cobra.Command) bool {
	for _, stream := range []any{cmd.InOrStdin(), cmd.OutOrStdout()} {
		file, ok := stream.(*os.File)
		if !ok {
			return false
		}
		info, err := file.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}

func newObservationListCommand(load func() (observationListBackend, error), terminal func(*cobra.Command) bool) *cobra.Command {
	var input protocol.ObservationListInput
	var provenance protocol.ProvenanceFilter
	var groups []listFilterSpec
	var asJSON, all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List observations interactively or with explicit filters",
		Long: "List observations with structured filters. Run without flags to open the interactive assistant. " +
			"For scripts, use flags; each --extension starts a new filter group.",
		Example: "  mnemo memories list\n" +
			"  mnemo memories list --project inventory\n" +
			"  mnemo memories list --project inventory --extension inventory --field quantity --min 10 --max 20\n" +
			"  mnemo memories list --all --json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			interactive := cmd.Flags().NFlag() == 0
			if interactive && !terminal(cmd) {
				return fmt.Errorf("interactive listing requires a terminal; use --all or explicit filters for scripts")
			}
			if all && input.ProjectID != "" {
				return fmt.Errorf("--all cannot be combined with --project")
			}
			if cmd.Flags().Changed("limit") && input.Limit <= 0 {
				return fmt.Errorf("--limit must be positive")
			}
			for _, flag := range provenanceFlags(&provenance) {
				if cmd.Flags().Changed(flag.name) && *flag.target == "" {
					return fmt.Errorf("--%s requires a nonempty identity", flag.name)
				}
			}
			filter, err := checkedProvenanceFilter(&provenance)
			if err != nil {
				return err
			}
			input.Provenance = filter
			api, err := load()
			if err != nil {
				return err
			}
			if interactive {
				return runInteractiveObservationList(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), api)
			}
			if len(groups) != 0 {
				schemas, err := api.ListExtensionSchemas(cmd.Context())
				if err != nil {
					return err
				}
				input.ExtensionFilters, err = buildListFilters(schemas, groups, input.ProjectID)
				if err != nil {
					return err
				}
			}
			page, err := api.ListObservations(cmd.Context(), input)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSONTo(cmd.OutOrStdout(), page)
			}
			return printObservationPage(cmd.OutOrStdout(), page, true)
		},
	}
	flags := cmd.Flags()
	for _, flag := range provenanceFlags(&provenance) {
		flags.StringVar(flag.target, flag.name, "", flag.description)
	}
	flags.StringVar(&input.ProjectID, "project", "", "Canonical project ID")
	flags.BoolVar(&all, "all", false, "List across all projects")
	flags.StringVar(&input.Type, "type", "", "Observation type")
	flags.StringVar(&input.Scope, "scope", "", "Scope: project or personal")
	flags.StringVar(&input.TopicKey, "topic", "", "Exact topic key")
	flags.StringSliceVar(&input.Tags, "tag", nil, "Required tags (repeatable)")
	flags.StringVar(&input.CreatedFrom, "created-from", "", "Inclusive creation time (RFC3339)")
	flags.StringVar(&input.CreatedBefore, "created-before", "", "Exclusive creation time (RFC3339)")
	flags.StringVar(&input.UpdatedFrom, "updated-from", "", "Inclusive update time (RFC3339)")
	flags.StringVar(&input.UpdatedBefore, "updated-before", "", "Exclusive update time (RFC3339)")
	flags.IntVar(&input.Limit, "limit", 0, "Page size (default: 10)")
	flags.StringVar(&input.Cursor, "cursor", "", "Continue from a previous page")
	flags.BoolVar(&asJSON, "json", false, "Output full records and pagination metadata as JSON")
	for _, flag := range []struct{ name, description string }{
		{"extension", "Extension namespace (starts a filter group; repeat for more fields)"},
		{"field", "Indexed field in the current filter group"},
		{"version", "Exact schema version (omit for all compatible versions)"},
		{"value", "Exact value (repeat for membership)"},
		{"min", "Inclusive minimum"},
		{"max", "Inclusive maximum"},
		{"greater-than", "Exclusive minimum"},
		{"less-than", "Exclusive maximum"},
	} {
		flags.Var(listFilterFlag{name: flag.name, groups: &groups}, flag.name, flag.description)
	}
	registerListCompletions(cmd, load, &groups)
	return cmd
}

func registerListCompletions(cmd *cobra.Command, load func() (observationListBackend, error), groups *[]listFilterSpec) {
	register := func(name string, complete func(*cobra.Command) ([]string, error)) {
		err := cmd.RegisterFlagCompletionFunc(name, func(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
			values, err := complete(cmd)
			if err != nil {
				cobra.CompErrorln(err.Error())
				return nil, cobra.ShellCompDirectiveError
			}
			var matches []string
			for _, value := range values {
				if strings.HasPrefix(value, prefix) {
					matches = append(matches, value)
				}
			}
			return matches, cobra.ShellCompDirectiveNoFileComp
		})
		if err != nil {
			panic(err) // static command construction error
		}
	}
	register("scope", func(*cobra.Command) ([]string, error) { return []string{"project", "personal"}, nil })
	register("project", func(cmd *cobra.Command) ([]string, error) {
		api, err := load()
		if err != nil {
			return nil, err
		}
		projects, err := api.ListProjects(cmd.Context())
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(projects))
		for _, project := range projects {
			out = append(out, project.ID+"\t"+project.Name)
		}
		sort.Strings(out)
		return out, nil
	})
	for _, name := range []string{"extension", "field", "version"} {
		register(name, func(cmd *cobra.Command) ([]string, error) {
			api, err := load()
			if err != nil {
				return nil, err
			}
			schemas, err := api.ListExtensionSchemas(cmd.Context())
			if err != nil {
				return nil, err
			}
			if name == "extension" {
				return listNamespaces(schemas), nil
			}
			if len(*groups) == 0 {
				return nil, nil
			}
			group := (*groups)[len(*groups)-1]
			if name == "version" {
				return listVersions(schemas, group.namespace), nil
			}
			return listFieldNames(schemas, group.namespace, group.version), nil
		})
	}
}

func printObservationPage(w io.Writer, page protocol.ObservationListOutput, showCursor bool) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%d observations on this page, %d matching in total.\n", len(page.Observations), page.TotalCount)
	for _, observation := range page.Observations {
		fmt.Fprintf(&b, "\n%s [%s] %s\n  %s\n", observation.CreatedAt, observation.Type, observation.Title, observation.Ref.String())
	}
	if showCursor && page.NextCursor != "" {
		fmt.Fprintf(&b, "\nNext cursor: %s\n", page.NextCursor)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
