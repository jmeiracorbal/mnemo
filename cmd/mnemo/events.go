package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/mapping"
	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/native"
	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
)

// runEvents only publishes to the controller. It deliberately does not open a
// Store: hook processes must never touch SQLite, even to initialize it.
func runEvents() {
	args := eventArgs()
	if len(args) == 0 {
		eventUsage()
		return
	}
	command := args[0]
	values, err := eventFlagValues(args[1:])
	if err != nil {
		eventFail(err)
	}

	if command == "map" {
		data, err := mapping.EventMapJSON(agents.Agent(values["agent"]))
		if err != nil {
			eventFail(err)
		}
		fmt.Println(string(data))
		return
	}

	project, directory := values["project"], values["directory"]
	if command == "publish" {
		if err := projectmarker.Validate(project, directory); err != nil {
			eventFail(err)
		}
	}
	api, err := loadMnemoClient()
	if err != nil { eventFail(err) }
	switch command {
	case "publish":
		event := protocol.Event{
			ID: uuid.NewString(), Type: values["type"], ProjectID: project,
			ExecutionKey: values["execution-key"], AgentID: values["agent"],
			NativeID: values["native-id"], Payload: json.RawMessage(values["payload"]),
			OccurredAt: time.Now().UTC(),
		}
		if err := api.PublishEvent(context.Background(), event); err != nil { eventFail(err) }
	case "invoke":
		payload := json.RawMessage(values["payload"])
		if values["agent"] == "" || values["native-id"] == "" || values["tool"] == "" {
			eventFail(fmt.Errorf("--agent, --native-id and --tool are required"))
		}
		var arguments map[string]any
		if err := json.Unmarshal(payload, &arguments); err != nil { eventFail(err) }
		if arguments == nil { eventFail(fmt.Errorf("--payload must be a JSON object")) }
		text, err := native.Invoke(context.Background(), api,
			project, directory, values["agent"], values["native-id"], values["tool"], arguments)
		if err != nil { eventFail(err) }
		fmt.Println(text)
	default:
		eventUsage()
	}
}

func eventFail(err error) {
	fmt.Fprintln(os.Stderr, "mnemo events:", err)
	os.Exit(1)
}

func eventArgs() []string {
	for index, arg := range os.Args {
		if arg == "events" {
			return os.Args[index+1:]
		}
	}
	return nil
}

func eventFlagValues(args []string) (map[string]string, error) {
	values := map[string]string{}
	for index := 0; index < len(args); index += 2 {
		if !strings.HasPrefix(args[index], "--") || index+1 >= len(args) {
			return nil, fmt.Errorf("flags must use --name value syntax")
		}
		key := strings.TrimPrefix(args[index], "--")
		if _, exists := values[key]; exists {
			return nil, fmt.Errorf("--%s was provided more than once", key)
		}
		values[key] = args[index+1]
	}
	return values, nil
}

func eventUsage() {
	fmt.Fprintln(os.Stderr, "usage: mnemo events publish --project PROJECT --directory DIR --agent AGENT --native-id ID --type TYPE --payload VALUE\n       mnemo events invoke --project PROJECT --directory DIR --agent AGENT --native-id ID --tool TOOL --payload JSON\n       mnemo events map [--agent AGENT]")
}
