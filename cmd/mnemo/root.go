package main

import (
	"context"
	"fmt"
	"io"

	"github.com/jmeiracorbal/mnemo/v2/internal/agentinit"
	"github.com/jmeiracorbal/mnemo/v2/internal/projectmarker"
	"github.com/spf13/cobra"
)

// newRootCommand defines the CLI menu in code. Leaf commands deliberately keep
// the existing argument parsers until they can be migrated independently; the
// command tree owns discovery and help without changing their contracts.
func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "mnemo",
		Short:         "Persistent memory for AI coding agents",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_ = cmd.Help()
			return fmt.Errorf("a command is required")
		},
	}
	root.Version = version
	root.SetVersionTemplate("mnemo {{.Version}}\n")

	root.AddCommand(
		command("search <query> [--type=TYPE] [--project=PROJECT] [--scope=SCOPE] [--limit=N] [--extension-filters=JSON] [--agent=ID] [--source=ID] [--tool=ID] [--model=ID] [--mcp-client=ID]", "Search memories", runSearch),
		command("get <mnemo://project-id/observations/sync-id>", "Read an observation using its stable Mnemo reference", runGet),
		extensionsCommand(),
		command("context [project]", "Show context from previous sessions", runContext),
		command("stats", "Show memory statistics", runStats),
		command("export [file]", "Export all memories to JSON", runExport),
		command("import <file.json>", "Import memories from JSON", runImport),
		command("init [--agent=AGENT] [--path=DIR] [--no-project-rules]", "Activate mnemo in the current project", runInit),
		command("migrate", "Migrate project identity", runMigrateProjects),
		command("mcp", "Start MCP server (stdio)", runMCP),
		&cobra.Command{
			Use: "projects",
			Short: "Manage known projects",
			Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				if err := cmd.Help(); err != nil {
					return err
				}
				return fmt.Errorf("a project subcommand is required")
			},
		},
		command("memories", "Review and curate memories", runMemories),
		command("session", "Manage memory sessions", runSession),
		command("events", "Publish durable agent events", runEvents),
		&cobra.Command{Use: "controller", Short: "Manage the installation-wide controller", RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }},
		command("credential --agent=AGENT", "Sign a tool-call credential from an agent hook payload on stdin", runCredential),
		command("json [KEY ...]", "Extract fields from JSON on stdin", runJSON),
		command("json-merge <file>", "Deep-merge JSON from stdin into a file", runJSONMerge),
		command("extract-transcript <file>", "Extract assistant text from a JSONL transcript", runExtractTranscript),
		command("install-instructions [--agent=AGENT]", "Install global agent instructions", runInstallInstructions),
		command("doctor [--json] [--fix] [--agent=AGENT] [--path=DIR] [--home=DIR] [--data-dir=DIR]", "Diagnose the installation; --fix repairs it", runDoctor),
		command("db", "Validate or apply database migrations", runDB),
		command("update [--check] [--yes] [--agent=AGENT] [--json] [--prerelease]", "Check for and install a newer mnemo release", runUpdate),
		command("setup", "Manage global agent setup", runSetup),
		&cobra.Command{Use: "version", Short: "Show version", Run: func(*cobra.Command, []string) { fmt.Printf("mnemo %s\n", version) }},
	)

	addCommandTree(root)
	return root
}

func command(use, short string, run func()) *cobra.Command {
	return &cobra.Command{
		Use:                use,
		Short:              short,
		DisableFlagParsing: true,
		Run: func(cmd *cobra.Command, args []string) {
			if hasHelpArg(args) {
				_ = cmd.Help()
				return
			}
			run()
		},
	}
}

func projectCommand(use, short string, run func(context.Context, io.Writer, []string) error) *cobra.Command {
	return &cobra.Command{
		Use: use,
		Short: short,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if hasHelpArg(args) {
				return cmd.Help()
			}
			if err := run(cmd.Context(), cmd.OutOrStdout(), args); err != nil {
				return fmt.Errorf("projects %s: %w", cmd.Name(), err)
			}
			return nil
		},
	}
}

func hasHelpArg(args []string) bool {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			return true
		}
	}
	return false
}

func addCommandTree(root *cobra.Command) {
	addChildren(root, "db",
		command("migrate [--data-dir=DIR] [--check] [--json]", "Validate or apply database migrations", runDBMigrate),
		command("recovery <snapshot|restore|verify> --release=VERSION", "Manage SQLite release recovery points", runDBRecovery),
	)
	addChildren(root, "setup",
		command("status [--json] [--agent=AGENT] [--home=DIR]", "Show global agent setup status", runSetupStatus),
		command("print-config AGENT [--home=DIR] [--mnemo-bin=PATH]", "Print manual setup config snippets", runSetupPrintConfig),
		command("refresh [--agent=AGENT] [--home=DIR] [--mnemo-bin=PATH]", "Refresh installed global setup files", runSetupRefresh),
		command("uninstall --agent=AGENT [--home=DIR]", "Remove global setup files", runSetupUninstall),
	)
	for _, agent := range append(agentinit.SupportedAgents, "all") {
		addChildren(root, "setup", command(agent, "Alias for setup refresh", runSetup))
	}
	addChildren(root, "projects",
		&cobra.Command{
			Use: "id <absolute-directory>",
			Short: "Read the canonical project identity from the workspace marker",
			Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				marker, err := projectmarker.Resolve(args[0])
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), marker.ID)
				return err
			},
		},
		projectCommand("list [--sort=FIELD] [--asc|--desc] [--unused-since=AGE] [--empty] [--json]", "List known projects", runProjectsList),
		projectCommand("merge --from=PROJECT --to=PROJECT (--dry-run|--yes) [--json]", "Merge duplicate project identities", runProjectsMerge),
		projectCommand("rename (--id=PROJECT|--path=DIR) --name=NAME (--dry-run|--yes) [--json]", "Rename project display metadata", runProjectsRename),
		projectCommand("prune (--id=PROJECT|--path=DIR) (--dry-run|--yes) [--json]", "Retire a project and its memory", runProjectsPrune),
	)
	addChildren(root, "memories",
		observationListCommand(),
		command("review [--project=PROJECT] [--scope=SCOPE] [--topic=TOPIC_KEY] [--limit=N] [--json]", "Review potential memory conflicts", runMemoriesReview),
		command("mark-reviewed OBSERVATION_ID [--reason=TEXT]", "Mark a memory as reviewed", runMemoriesMarkReviewed),
		command("mark-stale OBSERVATION_ID [--reason=TEXT]", "Mark a memory as stale", runMemoriesMarkStale),
		command("supersede OLD_ID --by=NEW_ID [--reason=TEXT]", "Mark a memory as superseded", runMemoriesSupersede),
		command("consolidate-topic --from=TOPIC --to=TOPIC (--dry-run|--yes) [--project=PROJECT] [--scope=SCOPE] [--json]", "Consolidate memory topic keys", runMemoriesConsolidateTopic),
	)
	addChildren(root, "session",
		command("exists ID", "Check whether a session exists", runSession),
		command("obs-count ID", "Count session observations", runSession),
		command("project-obs-count ID", "Count project observations", runSession),
	)
	addChildren(root, "controller",
		&cobra.Command{Use: "serve", Short: "Run the installation-wide controller", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return runController() }},
		controllerStatusCommand(),
		&cobra.Command{Use: "start", Short: "Start the managed controller", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return runControllerStart(cmd.OutOrStdout()) }},
		&cobra.Command{Use: "restart", Short: "Restart the controller and verify recovery", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return runControllerRestart(cmd.OutOrStdout()) }},
		&cobra.Command{Use: "preflight", Short: "Verify durable transport is safe to preserve across upgrade", RunE: func(*cobra.Command, []string) error {
			return runControllerPreflight()
		}},
		&cobra.Command{Use: "verify", Short: "Verify controller and SQLite readiness after upgrade", RunE: func(*cobra.Command, []string) error {
			return runControllerVerify()
		}},
		&cobra.Command{Use: "stop", Short: "Stop the managed controller", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
			return runControllerStop()
		}},
		&cobra.Command{Use:"transaction",Short:"Coordinate a persistent release transaction",DisableFlagParsing:true,RunE:func(cmd *cobra.Command,args []string)error{
			if hasHelpArg(args) {return cmd.Help()}
			return runControllerTransaction(args)
		}},
	)
	addChildren(root, "events",
		command("publish --project PROJECT --directory DIR --execution-key KEY --type TYPE --payload VALUE", "Publish a durable typed event", runEvents),
		command("invoke --project PROJECT --directory DIR --agent AGENT --native-id ID --tool TOOL --payload JSON", "Invoke a native agent tool through the controller", runEvents),
	)
}

func addChildren(root *cobra.Command, parentUse string, children ...*cobra.Command) {
	var parent *cobra.Command
	for _, candidate := range root.Commands() {
		if candidate.Name() == parentUse {
			parent = candidate
			break
		}
	}
	if parent != nil {
		parent.AddCommand(children...)
	}
}
