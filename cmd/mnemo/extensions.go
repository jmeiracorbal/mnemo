package main

import "github.com/spf13/cobra"

func extensionsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "extensions", Short: "Inspect registered schemas (configured in config.toml)"}
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List registered schema versions", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			api, err := loadMnemoClient()
			if err != nil {
				return err
			}
			schemas, err := api.ListExtensionSchemas(cmd.Context())
			if err != nil {
				return err
			}
			return printJSONTo(cmd.OutOrStdout(), schemas)
		},
	})
	return cmd
}
