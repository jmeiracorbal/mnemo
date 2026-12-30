# Go client

Use the public Go modules rather than importing controller or storage internals. The client locates the active installed controller using the data directory and validates the public protocol responses.


```bash
go get github.com/jmeiracorbal/mnemo/v2@latest
```


Example function (the application supplies its canonical project ID):

```go
package memory

import (
    "context"

    "github.com/jmeiracorbal/mnemo/v2/client"
    "github.com/jmeiracorbal/mnemo/v2/protocol"
)

func Search(ctx context.Context, dataDir, projectID, query string) ([]protocol.ObservationMatch, error) {
    api, err := client.New(dataDir)
    if err != nil {
        return nil, err
    }
    return api.Search(ctx, protocol.ObservationSearchInput{
        ProjectID: projectID,
        Query: query,
        Limit: 10,
    })
}
```

For mutations, supply a stable logical request ID and retain it with the original input when retrying after an uncertain result. Use typed resource references and typed errors rather than internal integer IDs or NATS subjects. Check `Health` before diagnosing controller availability. `CheckDeliveryFailures` is an installation-wide read-only query for recorded durable rejection and pending-failure metadata, not a broker queue API or proof of a particular mutation's completion.

Use `CheckProjectOwnership` with the validated workspace and reference project IDs when comparing scopes after project consolidation. It delegates equivalence to the controller; existing `Create`, `Get`, `Update` and `Delete` signatures and logical request IDs are unchanged.

See the [client API](https://github.com/jmeiracorbal/mnemo/blob/main/client/client.go) and [Public protocol](Public-Protocol). For typed extensions, exact content and conditional updates, see [Observation extensions](Observation-Extensions).

The controller owns session selection and transport ownership. For an execution-associated memory mutation, call `WriteSession(ctx, requestID, input)` with a `protocol.SessionWriteInput` carrying the explicit execution identity and exactly one observation, prompt or passive capture. Do not supply a stored session ID or resolve the session in a preceding command. Retry with the identical request ID and payload. The independent `ResolveSession` method remains available for explicit lifecycle use. The former `BindExecutionSession` method has been removed.

`ListOpenMCPInstances(ctx)` reads transport ownership through `session.mcp_instances.list`. `CloseSession(ctx, requestID, input)` uses the existing durable `session.close` command. The reader and closer capabilities are independent, and neither requires opening SQLite or accessing broker APIs.

Orphan detection uses the inventory's `CloseRequestID` as the durable request ID and supplies `ExpectedPID` and the opaque `ObservedTokens` in `SessionCloseInput`. The ID is stable for the observed session set, and the controller closes only still-owned sessions from that set. No process callback is passed to the controller; only the detector examines process liveness.
