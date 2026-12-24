package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jmeiracorbal/mnemo/v2/internal/events"
	mcpserver "github.com/jmeiracorbal/mnemo/v2/internal/mcp"
	"github.com/jmeiracorbal/mnemo/v2/internal/store"
	"github.com/mark3labs/mcp-go/server"
)

func runMCP() {
	// MCP deliberately loads only technical configuration. The global
	// controller owns Store and is the sole SQLite process.
	storeConfig, err := store.DefaultConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo: config error: %v\n", err)
		os.Exit(1)
	}
	cfg, err := events.LoadActiveConfig(storeConfig.DataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo: event config: %v\n", err)
		os.Exit(1)
	}
	backend, err := mcpserver.NewControllerBackend(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo: controller client: %v\n", err)
		os.Exit(1)
	}
	if err := backend.Health(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "mnemo: global controller unavailable: %v\n", err)
		os.Exit(1)
	}
	tools := ""
	for _, arg := range os.Args[2:] {
		if len(arg) > 8 && arg[:8] == "--tools=" {
			tools = arg[8:]
		}
	}

	allowlist := mcpserver.ResolveTools(tools)
	srv, runtime, err := mcpserver.NewServerWithRuntime(backend, version, allowlist)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnemo: mcp server: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := runtime.Close(closeCtx, backend); err != nil {
			fmt.Fprintf(os.Stderr, "mnemo: close MCP sessions: %v\n", err)
		}
	}()

	if err := server.ServeStdio(srv); err != nil {
		fmt.Fprintf(os.Stderr, "mnemo: mcp server error: %v\n", err)
		os.Exit(1)
	}
}
