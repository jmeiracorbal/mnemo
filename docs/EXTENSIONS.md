# Observation extensions

Extensions are a generic capability of Mnemo. An installation registers a namespace and immutable schema version without recompiling or defining application-specific SQLite columns. The schema describes scalar fields, not application behavior.

## Declare extensions in config.toml

Add the following to the existing installation configuration (`~/.mnemo/config.toml`). Preserve the existing `[events]` settings; the port below is the default.

```toml
[events]
port = 4222

[[extensions.inventory]]
version = 1

[extensions.inventory.fields.serial]
kind = "string"
required = true
indexed = true
unique = true

[extensions.inventory.fields.owner]
kind = "reference"
indexed = true

[extensions.inventory.fields.quantity]
kind = "integer"
indexed = true

[extensions.inventory.fields.active]
kind = "boolean"

[extensions.inventory.fields.weight]
kind = "number"
```

**Configuration changes trigger a controlled controller restart.** Mnemo compares the normalized configuration with the fingerprint of the active generation. Comment and formatting changes do not restart the controller. A changed configuration must be stable and pass TOML, schema-version, and port validation before the controller stops. Invalid edits are reported while the existing generation continues to serve requests. No extension is registered in the live controller.

```bash
mnemo controller status
mnemo controller restart
mnemo controller status --json
```

The same generation lifecycle is used by automatic and explicit restarts. The managed process closes its existing consumers, waits for in-flight store access, closes JetStream and SQLite, and reconstructs them using the validated configuration. Durable event and command streams, consumer identities, acknowledgment progress, and SQLite request identities are preserved. Previously persisted work is redelivered when necessary. The status reports `recovering` until work that existed at generation startup is acknowledged, then `running`. Release maintenance defers automatic restarts and rejects manual ones.

`mnemo controller start` and `mnemo controller stop` manage the installed native service; no systemctl, launchctl, or scheduled-task commands are required. The restart command verifies that a new generation reaches running state before reporting success. Clients resolve the active controller endpoint from installation runtime metadata, not an unapplied TOML edit. A request that arrives during the restart gap can fail; retry a logical write using its original request ID. The runtime status file is operational metadata, not an alternate configuration file.

Verify the registered schemas using `mnemo extensions list`. This is a read-only discovery command; the Go client exposes the same discovery through `ListExtensionSchemas`. There is no JSON configuration file or public schema-registration RPC.

The same definition can be loaded again without changing its identity. Registering a different definition at the same namespace/version is a conflict; a running controller rejects the edit before restarting, and a cold start with an invalid definition fails explicitly. The first version is 1. Successive versions add optional fields only; existing field types, constraints and names remain immutable. Each namespace is an array of tables. To evolve a schema, append a new table with the next version and its complete field definitions. For example, append the following to the inventory definition above:

```toml
[[extensions.inventory]]
version = 2

[extensions.inventory.fields.serial]
kind = "string"
required = true
indexed = true
unique = true

[extensions.inventory.fields.owner]
kind = "reference"
indexed = true

[extensions.inventory.fields.quantity]
kind = "integer"
indexed = true

[extensions.inventory.fields.active]
kind = "boolean"

[extensions.inventory.fields.weight]
kind = "number"

[extensions.inventory.fields.location]
kind = "string"
indexed = true
```

Versions are ordered by namespace and version before fingerprinting and registration. The controller checks the whole candidate against registered and pending versions before stopping the active generation, then repeats the check and installs all missing versions in a single transaction. Duplicate versions, gaps in the registered chain and incompatible successors are rejected without partial registration. Existing definitions need not be redeclared on an existing installation, but a fresh installation must declare the complete chain starting at version 1.

### Upgrade from v2.2.0

Before upgrading an installation with extensions, explicitly change each namespace header from `[extensions.inventory]` to `[[extensions.inventory]]` (using its actual namespace name). Keep the version, field tables, comments, whitespace and all other settings unchanged. The new controller accepts only arrays of tables; it does not rewrite configuration or support the old syntax. If the previous version is running during this edit, it may report the new syntax as invalid while retaining its active generation. Complete the release upgrade using the normal installation procedure. No database or observation conversion is needed.

 Observations explicitly select a version. No implicit upgrade or conversion is performed. Multiple namespaces may coexist on an observation. Historical definitions remain registered when removed from the configuration, so existing observations and their references are not invalidated.

Names are lowercase identifiers (letters, digits and underscore, starting with a letter). Types are string, signed 64-bit integer, finite IEEE-754 number, boolean and canonical Mnemo observation reference. Null, unregistered fields and wrong types are rejected. Required fields must be present in any attached namespace. A reference must resolve to an observation in the same project when written. Mnemo uses the stable observation sync identity internally; the public reference is reconstructed with the current project identity. Soft-deleted target observations retain historical identity, but normal reads of their content remain unavailable.

## Store and query

Go clients use the existing typed protocol:

```go
// The inventory schema has already been loaded at controller startup.
ref, err := api.Create(ctx, createID, protocol.ObservationCreateInput{
    ProjectID: projectID,
    Type: "asset",
    Title: "Registered device",
    Content: "Device installed in the laboratory.",
    Extensions: protocol.Extensions{
        "inventory": {
            Version: 1,
            Fields: map[string]json.RawMessage{
                "serial": json.RawMessage(`"ABC-123"`),
                "quantity": json.RawMessage(`2`),
            },
        },
    },
})
```

The observation's content remains ordinary knowledge. Extension values are returned by Get, Search and Timeline. Use `ExtensionFilters` on ObservationSearchInput to combine typed filters (AND) with ordinary text, type, project, scope, topic and tags. Each filter identifies a namespace, indexed field and typed JSON scalar. Omit `version` (or use zero) to match all registered versions containing the same compatible indexed field definition. A positive version selects that exact version. Fields added in later versions exclude older observations without that field. Unknown, unindexed or incompatible definitions and invalid values are rejected. Each filter is resolved once inside Mnemo and applied as a single parameterized predicate; observations are never duplicated or rewritten. Filtering occurs in SQLite before ranking/limit. Reference filters require an explicit project. The index is generic; no runtime SQL construction or per-namespace migration is needed. A unique field must be indexed, and is unique across an installation and all versions in its namespace. Soft-deleted observations retain their unique values until those records are permanently removed. Extended observations do not use content-hash deduplication; explicit topic upserts and durable request IDs retain their existing semantics.

MCP `mem_save` and `mem_update` accept an `extensions` JSON object (encoded as a tool argument string to preserve exact integer precision). `mem_search` accepts `extension_filters` as a JSON array string. These arguments are decoded into the public structured fields; nothing is inserted into the memory content. The CLI accepts `mnemo search "" --project=PROJECT --extension-filters='[{"namespace":"inventory","version":1,"field":"serial","value":"ABC-123"}]'`. Extension definitions are installation configuration, not an agent memory mutation. For a version-independent query use `--extension-filters='[{"namespace":"inventory","field":"serial","value":"ABC-123"}]'`. The same selector works in the Go client and MCP. The observation protocol uses JSON for data interchange, not configuration.

## Structured enumeration

Run `mnemo memories list` in a terminal to open the interactive assistant. Select a project, observation type, scope, registered extension, compatible or exact version, indexed field, condition and value. Add further extension filters as needed and move through results without copying cursors. No JSON or filter expression language is required.

For non-interactive use:

```sh
mnemo memories list --project stock
mnemo memories list --project stock --extension inventory --field quantity --min 2 --max 10
mnemo memories list --project stock --extension inventory --field status --value active --value pending
mnemo memories list --all --json
```

Each `--extension` starts a filter group. Supply its `--field`, optional `--version` and conditions afterwards; repeat the group for another field. The minimum and maximum are inclusive; use `--greater-than` and `--less-than` for exclusive bounds. Repeated `--value` selects any of the supplied values. Values are interpreted using the registered field type. Shell completion suggests registered project IDs, extension namespaces, versions and indexed fields. Use `--help` for other flags, `--json` for full machine-readable output, and `--cursor` to continue a scripted query with the same filters and limit.

For application and agent integrations, use the public `observation.list` operation, Go client's `ListObservations` or MCP `mem_list_observations` with its JSON `input` argument. Unlike search, this operation never uses textual ranking. The protocol payload, not the CLI syntax, is:

```json
{
  "project_id": "stock",
  "type": "asset",
  "extension_filters": [
    {"namespace": "inventory", "field": "quantity", "operator": "gte", "value": 2},
    {"namespace": "inventory", "field": "quantity", "operator": "lt", "value": 10}
  ],
  "limit": 10
}
```

The response contains full `observations`, `total_count` (all live matches, independent of the cursor), and `next_cursor` when more matches exist. Send the same query and limit with that cursor until it is absent. The default page size is 10, capped by the installation's search maximum (20 by default); larger or negative explicit sizes are rejected. The fixed order is native creation timestamp descending, then stable sync identity descending. A cursor is scoped to the effective filters, resolved schema versions, project, scope, page size and order. It is an opaque continuation position, not an authorization grant. Project and scope predicates are enforced on every request and its count.

Each page and its count use one SQLite read snapshot. Across pages there is no snapshot guarantee: new matches before the cursor will not be seen, deleted or modified matches may disappear, and matches entering the remaining range may appear. A stable result set is enumerated without gaps or duplicates. Restart from the first page when a fresh complete enumeration is needed. No separate cache, index service or stateful cursor is maintained.

The same indexed extension filters work in search and list. Omitted operator or `eq` uses one `value`; `in` uses a nonempty `values` array (up to 100); `gt`, `gte`, `lt`, `lte` use one value and support signed 64-bit integers, finite numbers and strings (SQLite binary collation on decoded strings). Ranges combine lower and upper filters with AND. Boolean and reference fields support equality and membership only. Exact integer comparison does not convert values to floating point. Optional `created_from` and `updated_from` are inclusive; `created_before` and `updated_before` are exclusive. All bounds are RFC3339 timestamps compared with SQLite's date functions (millisecond precision).

### Native agent integration

The Pi native adapter uses the same typed tool argument decoding as MCP. `mem_search` accepts `extension_filters` and uses the validated workspace project; `mem_list_observations` accepts the same structured `input` as MCP, including an explicit project filter and continuation cursor. `mem_save` and `mem_update` accept extension attachments, write options, request IDs and (for updates) expected revisions. Exact and strict writes require explicit stable request IDs. No alternate persistence path is used.

For Go integrations, `protocol.ResolveExtensionFilter` resolves the indexed field and compatible registered versions. The former equality-only `ExtensionSchema.NormalizeFilter` helper is removed; use the resolver and the field's `Normalize` method if local validation is needed. The public search and list inputs are unchanged.

### Reproducible query benchmarks

Run the following command to measure the actual store's indexed filtering, FTS and first/continuation pages with 1,000 and 10,000 observations spanning two compatible schema versions. Fixture creation is outside the measured read operations. Linux CI runs three iterations for each case and reports time and allocations; it checks result counts but does not impose a machine-dependent latency threshold.

```sh
go test ./internal/store -run '^

The public Go client continues to use `Create(ctx, requestID, input)`. Set `ObservationCreateInput.Mode` to `protocol.CreateStrict` (wire value `"strict"`) to require insertion rather than consolidation. The omitted mode and `"consolidate"` retain normal topic upsert and content deduplication behavior.

A strict create rejects an existing live normalized topic identity in the same project and scope, and rejects collisions with registered unique extension fields. It never updates the winning record or increments its revision or duplicate counters. Without a topic or unique field, a new strict request creates a fresh observation even if its text equals another record. Topic identity is evaluated at creation time; it does not impose permanent uniqueness on ordinary consolidation, imports or later updates. Unique extension constraints remain installation-wide and span compatible versions.

All public mutations reserve their existing durable request identity within the SQLite transaction before reading mutable state. A competing writer cannot pass the same identity check concurrently. Existing persistent uniqueness constraints on extension values and request IDs are retained. The final result and domain changes commit together; typed domain failures roll back partial mutations and record the failure outcome. No second identity registry or distributed lock is introduced.

Reuse exactly the same request ID and payload after a timeout or lost reply. A new request ID represents a new mutation. The stable public error code `conflict` now carries a machine-readable `reason` where applicable:

- `identity_exists`: existing topic identity or unique extension value.
- `stale_revision`: the expected revision differs from the stored revision.
- `request_id_reuse`: the request ID has already been used with a different operation or payload.

A missing resource still returns `not_found`. General schema-definition conflicts keep the existing conflict code without an identity reason. A repeated request returns its committed result, including a recorded typed failure.

MCP `mem_save` accepts `mode: "strict"` and requires an explicit stable `request_id` for strict writes. Reuse the ID and identical input for retries; use a new ID for a different write. Ordinary saves retain the existing default behavior.

## Conditional update

Read the observation revision using Get. Pass that number as `ExpectedRevision` in ObservationUpdateInput. The check and the complete update share the controller's SQLite transaction. A mismatch returns conflict with reason `stale_revision` and changes no observation or extension values. A successful update increments the native revision. Retrying a successful command with its original request ID returns the recorded response. Use a new request ID for a different mutation. Omit Extensions in ObservationChanges to preserve metadata; an explicit empty map removes all attachments. Supplying a nonempty map replaces the attached namespaces atomically. MCP uses `expected_revision` for the same check. No second revision counter is introduced.

## Exact content writes

Set `WriteMode: protocol.WriteExact` on `ObservationCreateInput` or `ObservationUpdateInput` (wire field `write_mode: "exact"`). The default, `capture`, preserves ordinary memory sanitization, trimming, truncation and consolidation behavior.

Exact writes preserve the supplied UTF-8 title and content, including whitespace, line endings and Unicode. The guarantee applies to decoded string values, not the encoding of the surrounding RPC envelope. The existing `limits.get` / `Limits` field `max_observation_length` is measured in UTF-8 **bytes** and applies to content, not the title. No limit is increased. Exact writes reject content larger than that limit rather than appending a truncation marker.

Optional `ContentFormat: protocol.ContentJSON` (wire field `content_format: "json"`) validates the entire supplied content as one JSON value. This is a per-write assertion, not a persisted media type or domain schema. The original JSON text is stored without parsing it into database fields, canonicalizing it or reserializing it. Private markers are rejected in raw title/content and in decoded JSON string values and keys, including escaped markers; exact mode does not disable privacy protections.

```go
input := protocol.ObservationCreateInput{
    ProjectID: "stock",
    Type: "asset",
    Title: "Inventory snapshot",
    Content: "{\n  \"quantity\": 10\n}\n",
    Mode: protocol.CreateStrict,
    WriteMode: protocol.WriteExact,
    ContentFormat: protocol.ContentJSON,
}
ref, err := api.Create(ctx, requestID, input)
```

Use strict identity creation when a new identity is required. Exact creation without strict mode may still consolidate an existing topic; it never uses normalized-text deduplication to return content different from what was supplied. Updates can use `ExpectedRevision` with exact mode. A rejected write leaves the observation, revision, tags, extension values and indexes unchanged. The durable ledger records the outcome; retry with the same request ID and payload.

Typed failures: `content_too_large` for the byte limit, `privacy_restricted` for private markers, `invalid_content` for invalid UTF-8 or declared JSON, and `invalid_request` for incompatible write options. Existing identity and revision conflicts retain their conflict reasons. No rejected private value is included in the error message.

MCP `mem_save` and `mem_update` accept `write_mode`, optional `content_format` and an explicit `request_id` for exact writes. Keep the same request ID and input when retrying.

## Portability

The existing archive export includes extension schema versions and structured observation attachments. Import verifies all bundled definitions against the schemas already registered by the controller. An unknown definition is rejected; declare its version in config.toml and let the controller complete its validated restart before importing. Import then restores all observation identities before validating their references. Archives cannot register or redefine schemas. A conflicting schema, reference or existing attachment rejects the archive transaction rather than silently dropping metadata. Importing the same archive is idempotent. Transfer requires installations supporting the extension contract. This is archive-based transfer, not continuous cross-installation replication or distributed locking; no new synchronization service is introduced.

The database migration adds generic registry and field tables, lookup and uniqueness indexes. The original observation content and identifiers are not rewritten.
 -bench '^BenchmarkObservationQueries

The public Go client continues to use `Create(ctx, requestID, input)`. Set `ObservationCreateInput.Mode` to `protocol.CreateStrict` (wire value `"strict"`) to require insertion rather than consolidation. The omitted mode and `"consolidate"` retain normal topic upsert and content deduplication behavior.

A strict create rejects an existing live normalized topic identity in the same project and scope, and rejects collisions with registered unique extension fields. It never updates the winning record or increments its revision or duplicate counters. Without a topic or unique field, a new strict request creates a fresh observation even if its text equals another record. Topic identity is evaluated at creation time; it does not impose permanent uniqueness on ordinary consolidation, imports or later updates. Unique extension constraints remain installation-wide and span compatible versions.

All public mutations reserve their existing durable request identity within the SQLite transaction before reading mutable state. A competing writer cannot pass the same identity check concurrently. Existing persistent uniqueness constraints on extension values and request IDs are retained. The final result and domain changes commit together; typed domain failures roll back partial mutations and record the failure outcome. No second identity registry or distributed lock is introduced.

Reuse exactly the same request ID and payload after a timeout or lost reply. A new request ID represents a new mutation. The stable public error code `conflict` now carries a machine-readable `reason` where applicable:

- `identity_exists`: existing topic identity or unique extension value.
- `stale_revision`: the expected revision differs from the stored revision.
- `request_id_reuse`: the request ID has already been used with a different operation or payload.

A missing resource still returns `not_found`. General schema-definition conflicts keep the existing conflict code without an identity reason. A repeated request returns its committed result, including a recorded typed failure.

MCP `mem_save` accepts `mode: "strict"` and requires an explicit stable `request_id` for strict writes. Reuse the ID and identical input for retries; use a new ID for a different write. Ordinary saves retain the existing default behavior.

## Conditional update

Read the observation revision using Get. Pass that number as `ExpectedRevision` in ObservationUpdateInput. The check and the complete update share the controller's SQLite transaction. A mismatch returns conflict with reason `stale_revision` and changes no observation or extension values. A successful update increments the native revision. Retrying a successful command with its original request ID returns the recorded response. Use a new request ID for a different mutation. Omit Extensions in ObservationChanges to preserve metadata; an explicit empty map removes all attachments. Supplying a nonempty map replaces the attached namespaces atomically. MCP uses `expected_revision` for the same check. No second revision counter is introduced.

## Exact content writes

Set `WriteMode: protocol.WriteExact` on `ObservationCreateInput` or `ObservationUpdateInput` (wire field `write_mode: "exact"`). The default, `capture`, preserves ordinary memory sanitization, trimming, truncation and consolidation behavior.

Exact writes preserve the supplied UTF-8 title and content, including whitespace, line endings and Unicode. The guarantee applies to decoded string values, not the encoding of the surrounding RPC envelope. The existing `limits.get` / `Limits` field `max_observation_length` is measured in UTF-8 **bytes** and applies to content, not the title. No limit is increased. Exact writes reject content larger than that limit rather than appending a truncation marker.

Optional `ContentFormat: protocol.ContentJSON` (wire field `content_format: "json"`) validates the entire supplied content as one JSON value. This is a per-write assertion, not a persisted media type or domain schema. The original JSON text is stored without parsing it into database fields, canonicalizing it or reserializing it. Private markers are rejected in raw title/content and in decoded JSON string values and keys, including escaped markers; exact mode does not disable privacy protections.

```go
input := protocol.ObservationCreateInput{
    ProjectID: "stock",
    Type: "asset",
    Title: "Inventory snapshot",
    Content: "{\n  \"quantity\": 10\n}\n",
    Mode: protocol.CreateStrict,
    WriteMode: protocol.WriteExact,
    ContentFormat: protocol.ContentJSON,
}
ref, err := api.Create(ctx, requestID, input)
```

Use strict identity creation when a new identity is required. Exact creation without strict mode may still consolidate an existing topic; it never uses normalized-text deduplication to return content different from what was supplied. Updates can use `ExpectedRevision` with exact mode. A rejected write leaves the observation, revision, tags, extension values and indexes unchanged. The durable ledger records the outcome; retry with the same request ID and payload.

Typed failures: `content_too_large` for the byte limit, `privacy_restricted` for private markers, `invalid_content` for invalid UTF-8 or declared JSON, and `invalid_request` for incompatible write options. Existing identity and revision conflicts retain their conflict reasons. No rejected private value is included in the error message.

MCP `mem_save` and `mem_update` accept `write_mode`, optional `content_format` and an explicit `request_id` for exact writes. Keep the same request ID and input when retrying.

## Portability

The existing archive export includes extension schema versions and structured observation attachments. Import verifies all bundled definitions against the schemas already registered by the controller. An unknown definition is rejected; declare its version in config.toml and let the controller complete its validated restart before importing. Import then restores all observation identities before validating their references. Archives cannot register or redefine schemas. A conflicting schema, reference or existing attachment rejects the archive transaction rather than silently dropping metadata. Importing the same archive is idempotent. Transfer requires installations supporting the extension contract. This is archive-based transfer, not continuous cross-installation replication or distributed locking; no new synchronization service is introduced.

The database migration adds generic registry and field tables, lookup and uniqueness indexes. The original observation content and identifiers are not rewritten.
 -benchtime=3x -benchmem -count=1
```

## Strict creation

The public Go client continues to use `Create(ctx, requestID, input)`. Set `ObservationCreateInput.Mode` to `protocol.CreateStrict` (wire value `"strict"`) to require insertion rather than consolidation. The omitted mode and `"consolidate"` retain normal topic upsert and content deduplication behavior.

A strict create rejects an existing live normalized topic identity in the same project and scope, and rejects collisions with registered unique extension fields. It never updates the winning record or increments its revision or duplicate counters. Without a topic or unique field, a new strict request creates a fresh observation even if its text equals another record. Topic identity is evaluated at creation time; it does not impose permanent uniqueness on ordinary consolidation, imports or later updates. Unique extension constraints remain installation-wide and span compatible versions.

All public mutations reserve their existing durable request identity within the SQLite transaction before reading mutable state. A competing writer cannot pass the same identity check concurrently. Existing persistent uniqueness constraints on extension values and request IDs are retained. The final result and domain changes commit together; typed domain failures roll back partial mutations and record the failure outcome. No second identity registry or distributed lock is introduced.

Reuse exactly the same request ID and payload after a timeout or lost reply. A new request ID represents a new mutation. The stable public error code `conflict` now carries a machine-readable `reason` where applicable:

- `identity_exists`: existing topic identity or unique extension value.
- `stale_revision`: the expected revision differs from the stored revision.
- `request_id_reuse`: the request ID has already been used with a different operation or payload.

A missing resource still returns `not_found`. General schema-definition conflicts keep the existing conflict code without an identity reason. A repeated request returns its committed result, including a recorded typed failure.

MCP `mem_save` accepts `mode: "strict"` and requires an explicit stable `request_id` for strict writes. Reuse the ID and identical input for retries; use a new ID for a different write. Ordinary saves retain the existing default behavior.

## Conditional update

Read the observation revision using Get. Pass that number as `ExpectedRevision` in ObservationUpdateInput. The check and the complete update share the controller's SQLite transaction. A mismatch returns conflict with reason `stale_revision` and changes no observation or extension values. A successful update increments the native revision. Retrying a successful command with its original request ID returns the recorded response. Use a new request ID for a different mutation. Omit Extensions in ObservationChanges to preserve metadata; an explicit empty map removes all attachments. Supplying a nonempty map replaces the attached namespaces atomically. MCP uses `expected_revision` for the same check. No second revision counter is introduced.

## Exact content writes

Set `WriteMode: protocol.WriteExact` on `ObservationCreateInput` or `ObservationUpdateInput` (wire field `write_mode: "exact"`). The default, `capture`, preserves ordinary memory sanitization, trimming, truncation and consolidation behavior.

Exact writes preserve the supplied UTF-8 title and content, including whitespace, line endings and Unicode. The guarantee applies to decoded string values, not the encoding of the surrounding RPC envelope. The existing `limits.get` / `Limits` field `max_observation_length` is measured in UTF-8 **bytes** and applies to content, not the title. No limit is increased. Exact writes reject content larger than that limit rather than appending a truncation marker.

Optional `ContentFormat: protocol.ContentJSON` (wire field `content_format: "json"`) validates the entire supplied content as one JSON value. This is a per-write assertion, not a persisted media type or domain schema. The original JSON text is stored without parsing it into database fields, canonicalizing it or reserializing it. Private markers are rejected in raw title/content and in decoded JSON string values and keys, including escaped markers; exact mode does not disable privacy protections.

```go
input := protocol.ObservationCreateInput{
    ProjectID: "stock",
    Type: "asset",
    Title: "Inventory snapshot",
    Content: "{\n  \"quantity\": 10\n}\n",
    Mode: protocol.CreateStrict,
    WriteMode: protocol.WriteExact,
    ContentFormat: protocol.ContentJSON,
}
ref, err := api.Create(ctx, requestID, input)
```

Use strict identity creation when a new identity is required. Exact creation without strict mode may still consolidate an existing topic; it never uses normalized-text deduplication to return content different from what was supplied. Updates can use `ExpectedRevision` with exact mode. A rejected write leaves the observation, revision, tags, extension values and indexes unchanged. The durable ledger records the outcome; retry with the same request ID and payload.

Typed failures: `content_too_large` for the byte limit, `privacy_restricted` for private markers, `invalid_content` for invalid UTF-8 or declared JSON, and `invalid_request` for incompatible write options. Existing identity and revision conflicts retain their conflict reasons. No rejected private value is included in the error message.

MCP `mem_save` and `mem_update` accept `write_mode`, optional `content_format` and an explicit `request_id` for exact writes. Keep the same request ID and input when retrying.

## Portability

The existing archive export includes extension schema versions and structured observation attachments. Import verifies all bundled definitions against the schemas already registered by the controller. An unknown definition is rejected; declare its version in config.toml and let the controller complete its validated restart before importing. Import then restores all observation identities before validating their references. Archives cannot register or redefine schemas. A conflicting schema, reference or existing attachment rejects the archive transaction rather than silently dropping metadata. Importing the same archive is idempotent. Transfer requires installations supporting the extension contract. This is archive-based transfer, not continuous cross-installation replication or distributed locking; no new synchronization service is introduced.

The database migration adds generic registry and field tables, lookup and uniqueness indexes. The original observation content and identifiers are not rewritten.
