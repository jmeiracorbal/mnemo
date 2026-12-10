package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/spf13/cobra"
)

func observationListCommand() *cobra.Command {
	return &cobra.Command{
		Use: "list <JSON>",
		Short: "List observations with structured filters and a continuation cursor",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var input protocol.ObservationListInput
			decoder := json.NewDecoder(strings.NewReader(args[0]))
			decoder.DisallowUnknownFields()
			if !json.Valid([]byte(args[0])) || !strings.HasPrefix(strings.TrimSpace(args[0]), "{") {
				return fmt.Errorf("expected a JSON observation.list object")
			}
			if err := decoder.Decode(&input); err != nil {
				return err
			}
			api, err := loadMnemoClient()
			if err != nil {
				return err
			}
			page, err := api.ListObservations(cmd.Context(), input)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(page)
		},
	}
}
