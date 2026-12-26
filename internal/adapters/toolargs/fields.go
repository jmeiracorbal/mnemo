package toolargs

import (
	"fmt"
	"math"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
)

// String reads an optional string. Only an absent argument is treated as omitted.
func String(args map[string]any, name string) (string, error) {
	raw, ok := args[name]
	if !ok {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", name)
	}
	return value, nil
}

// RequiredString validates presence and type without modifying the supplied text.
func RequiredString(args map[string]any, name string) (string, error) {
	value, err := String(args, name)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	return value, nil
}

// integer accepts the JSON number representation used by both agent transports.
// Defaults are applied only to absent fields; malformed values are errors.
func integer(args map[string]any, name string, defaultValue int, min, max int64) (int, error) {
	raw, present := args[name]
	if !present {
		return defaultValue, nil
	}
	value, ok := raw.(float64)
	if !ok || math.Trunc(value) != value || value < float64(min) || value > float64(max) {
		return 0, fmt.Errorf("%s must be an integer between %d and %d", name, min, max)
	}
	return int(value), nil
}

func boolean(args map[string]any, name string, defaultValue bool) (bool, error) {
	raw, present := args[name]
	if !present {
		return defaultValue, nil
	}
	value, ok := raw.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be a boolean", name)
	}
	return value, nil
}

// Workspace validates explicit tool metadata at the marker authority.
func Workspace(args map[string]any) (project, directory string, err error) {
	project, err = RequiredString(args, "project")
	if err != nil {
		return "", "", err
	}
	directory, err = RequiredString(args, "directory")
	if err != nil {
		return "", "", err
	}
	if err := projectmarker.Validate(project, directory); err != nil {
		return "", "", err
	}
	return project, directory, nil
}
