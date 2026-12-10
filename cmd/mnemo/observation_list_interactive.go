package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

type observationListPrompt struct {
	in  *bufio.Reader
	out io.Writer
}

func (p observationListPrompt) line(label string) (string, error) {
	if _, err := fmt.Fprint(p.out, label); err != nil {
		return "", err
	}
	value, err := p.in.ReadString('\n')
	if err != nil && (err != io.EOF || len(value) == 0) {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r"), nil
}

func (p observationListPrompt) choose(label string, choices []string) (int, error) {
	for {
		if _, err := fmt.Fprintln(p.out, label); err != nil {
			return 0, err
		}
		for i, choice := range choices {
			if _, err := fmt.Fprintf(p.out, "  %d. %s\n", i+1, choice); err != nil {
				return 0, err
			}
		}
		answer, err := p.line("Select [1]: ")
		if err != nil {
			return 0, err
		}
		answer = strings.TrimSpace(answer)
		if answer == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(answer)
		if err == nil && n >= 1 && n <= len(choices) {
			return n - 1, nil
		}
		if _, err := fmt.Fprintln(p.out, "Select a number from the list."); err != nil {
			return 0, err
		}
	}
}

func (p observationListPrompt) scalar(field protocol.ExtensionField) (string, error) {
	for {
		value, err := p.line(fmt.Sprintf("Value (%s): ", field.Kind))
		if err != nil {
			return "", err
		}
		if _, err := listScalar(field, value); err == nil {
			return value, nil
		} else if _, writeErr := fmt.Fprintln(p.out, err); writeErr != nil {
			return "", writeErr
		}
	}
}

func runInteractiveObservationList(ctx context.Context, in io.Reader, out io.Writer, api observationListBackend) error {
	projects, err := api.ListProjects(ctx)
	if err != nil {
		return err
	}
	sort.Slice(projects, func(i, j int) bool {
		if projects[i].Name == projects[j].Name {
			return projects[i].ID < projects[j].ID
		}
		return projects[i].Name < projects[j].Name
	})
	schemas, err := api.ListExtensionSchemas(ctx)
	if err != nil {
		return err
	}
	p := observationListPrompt{in: bufio.NewReader(in), out: out}
	input, err := p.filters(projects, schemas)
	if err != nil {
		return err
	}
	for {
		page, err := api.ListObservations(ctx, input)
		if err != nil {
			return err
		}
		if err := printObservationPage(out, page, false); err != nil {
			return err
		}
		if page.NextCursor == "" {
			return nil
		}
		choice, err := p.choose("More observations are available", []string{"Finish", "Next page"})
		if err != nil {
			return err
		}
		if choice == 0 {
			return nil
		}
		input.Cursor = page.NextCursor
	}
}

func (p observationListPrompt) filters(projects []protocol.ProjectSummary, schemas []protocol.ExtensionSchema) (protocol.ObservationListInput, error) {
	var input protocol.ObservationListInput
	choices := []string{"All projects"}
	for _, project := range projects {
		choices = append(choices, fmt.Sprintf("%s (%s)", project.Name, project.ID))
	}
	choice, err := p.choose("Project", choices)
	if err != nil {
		return input, err
	}
	if choice > 0 {
		input.ProjectID = projects[choice-1].ID
	}
	input.Type, err = p.line("Observation type (blank for all): ")
	if err != nil {
		return input, err
	}
	scopes := []string{"All scopes", "project", "personal"}
	choice, err = p.choose("Scope", scopes)
	if err != nil {
		return input, err
	}
	if choice > 0 {
		input.Scope = scopes[choice]
	}
	var groups []listFilterSpec
	namespaces := append([]string{"No more extension filters"}, listNamespaces(schemas)...)
	for len(namespaces) > 1 {
		choice, err := p.choose("Extension filter", namespaces)
		if err != nil {
			return input, err
		}
		if choice == 0 {
			break
		}
		group, err := p.extensionFilter(namespaces[choice], schemas, input.ProjectID)
		if err != nil {
			return input, err
		}
		groups = append(groups, group)
	}
	input.ExtensionFilters, err = buildListFilters(schemas, groups, input.ProjectID)
	if err != nil {
		return input, err
	}
	for {
		value, err := p.line("Page size [10]: ")
		if err != nil {
			return input, err
		}
		if strings.TrimSpace(value) == "" {
			break
		}
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err == nil && n > 0 {
			input.Limit = n
			break
		}
		if _, err := fmt.Fprintln(p.out, "Enter a positive page size."); err != nil {
			return input, err
		}
	}
	return input, nil
}

func (p observationListPrompt) extensionFilter(namespace string, schemas []protocol.ExtensionSchema, project string) (listFilterSpec, error) {
	group := listFilterSpec{namespace: namespace}
	versions := append([]string{"All compatible versions"}, listVersions(schemas, namespace)...)
	choice, err := p.choose("Schema version", versions)
	if err != nil {
		return group, err
	}
	if choice > 0 {
		group.version, err = strconv.ParseInt(versions[choice], 10, 64)
		if err != nil {
			return group, err
		}
	}
	definitions := indexedListFields(schemas, namespace, group.version)
	var fields []string
	for _, name := range listFieldNames(schemas, namespace, group.version) {
		if definitions[name].Kind != protocol.FieldReference || project != "" {
			fields = append(fields, name)
		}
	}
	if len(fields) == 0 {
		return group, fmt.Errorf("no indexed fields available; reference fields require a project")
	}
	choice, err = p.choose("Field", fields)
	if err != nil {
		return group, err
	}
	group.field = fields[choice]
	field := definitions[group.field]
	labels := []string{"Equals", "One of several values"}
	operators := []protocol.FilterOperator{protocol.FilterEqual, protocol.FilterIn}
	if listOrderable(field.Kind) {
		labels = append(labels, "At least", "At most", "Greater than", "Less than", "Between (inclusive)")
		operators = append(operators, protocol.FilterGreaterEqual, protocol.FilterLessEqual, protocol.FilterGreater, protocol.FilterLess, protocol.FilterGreaterEqual)
	}
	choice, err = p.choose("Condition", labels)
	if err != nil {
		return group, err
	}
	value, err := p.scalar(field)
	if err != nil {
		return group, err
	}
	condition := listFilterCondition{operator: operators[choice], values: []string{value}}
	if condition.operator == protocol.FilterIn {
		for len(condition.values) < 100 {
			more, err := p.choose("Add another value?", []string{"Done", "Add value"})
			if err != nil {
				return group, err
			}
			if more == 0 {
				break
			}
			value, err := p.scalar(field)
			if err != nil {
				return group, err
			}
			condition.values = append(condition.values, value)
		}
	}
	group.conditions = append(group.conditions, condition)
	if labels[choice] == "Between (inclusive)" {
		if _, err := fmt.Fprintln(p.out, "Upper bound"); err != nil {
			return group, err
		}
		value, err := p.scalar(field)
		if err != nil {
			return group, err
		}
		group.conditions = append(group.conditions, listFilterCondition{protocol.FilterLessEqual, []string{value}})
	}
	return group, nil
}
