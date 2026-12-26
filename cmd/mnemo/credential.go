package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/internal/adapters/agents"
	"github.com/jmeiracorbal/mnemo/v2/internal/requestauth"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
)

// runCredential is the agent-neutral half of request authentication for hooks.
// It reads the agent's pre-tool hook payload on stdin, lets the selected
// adapter interpret it, signs the call and prints the adapter's hook response.
// Every failure prints the adapter's denial: a call is never forwarded
// unauthenticated.
func runCredential() {
	agent, err := credentialAgent(os.Args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "mnemo credential:", err)
		os.Exit(1)
	}
	adapter, ok := agents.CredentialAdapterFor(agents.Agent(agent))
	if !ok {
		fmt.Fprintf(os.Stderr, "mnemo credential: agent %q does not use hook credentials\n", agent)
		os.Exit(1)
	}
	payload, err := io.ReadAll(os.Stdin)
	if err == nil {
		var response []byte
		response, err = signToolCall(adapter, payload)
		if err == nil {
			fmt.Println(string(response))
			return
		}
	}
	fmt.Fprintln(os.Stderr, "mnemo credential:", err)
	fmt.Println(string(adapter.DenyHookResponse("mnemo: " + err.Error())))
}

func credentialAgent(args []string) (string, error) {
	for _, arg := range args {
		if value, ok := strings.CutPrefix(arg, "--agent="); ok && strings.TrimSpace(value) != "" {
			return value, nil
		}
	}
	return "", errors.New("usage: mnemo credential --agent=AGENT (hook payload on stdin)")
}

func signToolCall(adapter agents.CredentialAdapter, payload []byte) ([]byte, error) {
	call, err := adapter.ParseToolCallHook(payload)
	if err != nil {
		return nil, err
	}
	marker, err := projectmarker.Resolve(call.Workspace)
	if err != nil {
		return nil, err
	}
	config, err := store.DefaultConfig()
	if err != nil {
		return nil, err
	}
	key, err := requestauth.LoadKey(config.DataDir)
	if err != nil {
		return nil, err
	}
	signer, err := requestauth.NewSigner(key)
	if err != nil {
		return nil, err
	}
	credential, err := signer.Sign(call.NativeID, requestauth.Request{
		Agent: string(adapter.Agent()), Project: marker.ID, Action: call.Action, Arguments: call.Arguments,
		Omit: []string{adapter.CredentialArgument()},
	})
	if err != nil {
		return nil, err
	}
	return adapter.CredentialHookResponse(call, credential)
}
