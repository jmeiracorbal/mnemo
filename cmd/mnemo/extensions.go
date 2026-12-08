package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/google/uuid"
	"github.com/jmeiracorbal/mnemo/v2/protocol"
	"github.com/spf13/cobra"
)

func extensionsCommand()*cobra.Command {
	cmd:=&cobra.Command{Use:"extensions",Short:"Manage installation extension schemas"}
	cmd.AddCommand(&cobra.Command{
		Use:"list",Short:"List registered schema versions",Args:cobra.NoArgs,
		RunE:func(cmd *cobra.Command,_ []string)error{
			api,err:=loadMnemoClient()
			if err!=nil { return err }
			schemas,err:=api.ListExtensionSchemas(cmd.Context())
			if err!=nil { return err }
			return printJSONTo(cmd.OutOrStdout(),schemas)
		},
	})
	register:=&cobra.Command{
		Use:"register <schema.json>",Short:"Register an immutable extension schema version",Args:cobra.ExactArgs(1),
		RunE:func(cmd *cobra.Command,args []string)error{
			file,err:=os.Open(args[0])
			if err!=nil { return err }
			defer func(){_ = file.Close()}()
			decoder:=json.NewDecoder(file)
			decoder.DisallowUnknownFields()
			var schema protocol.ExtensionSchema
			if err:=decoder.Decode(&schema);err!=nil { return err }
			var extra any
			if err:=decoder.Decode(&extra);err!=io.EOF { return fmt.Errorf("schema file must contain one JSON object") }
			if err:=schema.Validate();err!=nil { return err }
			id,err:=cmd.Flags().GetString("request-id")
			if err!=nil { return err }
			if id=="" { id=uuid.NewString() }
			api,err:=loadMnemoClient()
			if err!=nil { return err }
			registered,err:=api.RegisterExtensionSchema(cmd.Context(),id,schema)
			if err!=nil { return err }
			return printJSONTo(cmd.OutOrStdout(),registered)
		},
	}
	register.Flags().String("request-id","","Stable command identity for explicit retries")
	cmd.AddCommand(register)
	return cmd
}
