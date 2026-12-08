# Observation extensions

Extensions are a generic capability of Mnemo. An installation registers a namespace and immutable schema version without recompiling or defining application-specific SQLite columns. The schema describes scalar fields, not application behavior.

## Register a schema

Save the following as `schema.json`:

```json
{
  "namespace": "inventory",
  "version": 1,
  "fields": {
    "serial": {"kind":"string","required":true,"indexed":true,"unique":true},
    "owner": {"kind":"reference","indexed":true},
    "quantity": {"kind":"integer","indexed":true},
    "active": {"kind":"boolean"},
    "weight": {"kind":"number"}
  }
}
```

Run `mnemo extensions register schema.json`. The same definition can be registered again without changing its identity. Registering a different definition at the same namespace/version is a conflict. The first version is 1. Successive versions add optional fields only; existing field types, constraints and names remain immutable. Observations explicitly select a version. No implicit upgrade or conversion is performed. Multiple namespaces may coexist on an observation.

Names are lowercase identifiers (letters, digits and underscore, starting with a letter). Types are string, signed 64-bit integer, finite IEEE-754 number, boolean and canonical Mnemo observation reference. Null, unregistered fields and wrong types are rejected. Required fields must be present in any attached namespace. A reference must resolve to an observation in the same project when written. Mnemo uses the stable observation sync identity internally; the public reference is reconstructed with the current project identity. Soft-deleted target observations retain historical identity, but normal reads of their content remain unavailable.

## Store and query

Go clients use the existing typed protocol:

```go
schema, err := api.RegisterExtensionSchema(ctx, requestID, definition)
// Check err before continuing.
ref, err := api.Create(ctx, createID, protocol.ObservationCreateInput{
    ProjectID: projectID,
    Type: "asset",
    Title: "Registered device",
    Content: "Device installed in the laboratory.",
    Extensions: protocol.Extensions{
        schema.Namespace: {
            Version: schema.Version,
            Fields: map[string]json.RawMessage{
                "serial": json.RawMessage(`"ABC-123"`),
                "quantity": json.RawMessage(`2`),
            },
        },
    },
})
```

The observation's content remains ordinary knowledge. Extension values are returned by Get, Search and Timeline. Use `ExtensionFilters` on ObservationSearchInput to combine equality filters (AND) with ordinary text, type, project, scope, topic and tags. Each filter identifies a namespace, exact version, indexed field and typed JSON scalar. Filtering occurs in SQLite before ranking/limit. Reference filters require an explicit project. The index is generic; no runtime SQL construction or per-namespace migration is needed. A unique field must be indexed, and is unique across an installation and all versions in its namespace. Soft-deleted observations retain their unique values until those records are permanently removed. Extended observations do not use content-hash deduplication; explicit topic upserts and durable request IDs retain their existing semantics.

MCP `mem_save` and `mem_update` accept an `extensions` JSON object (encoded as a tool argument string to preserve exact integer precision). `mem_search` accepts `extension_filters` as a JSON array string. These arguments are decoded into the public structured fields; nothing is inserted into the memory content. The CLI accepts `mnemo search "" --project=PROJECT --extension-filters='[{"namespace":"inventory","version":1,"field":"serial","value":"ABC-123"}]'`. Schema registration is installation administration through the CLI or Go client, not an agent memory mutation.

## Conditional update

Read the observation revision using Get. Pass that number as `ExpectedRevision` in ObservationUpdateInput. The check and the complete update share the controller's SQLite transaction. A mismatch returns conflict and changes no observation or extension values. A successful update increments the native revision. Retrying a successful command with its original request ID returns the recorded response. Use a new request ID for a different mutation. Omit Extensions in ObservationChanges to preserve metadata; an explicit empty map removes all attachments. Supplying a nonempty map replaces the attached namespaces atomically. MCP uses `expected_revision` for the same check. No second revision counter is introduced.

## Portability

The existing archive export includes extension schema versions and structured observation attachments. Import registers the definitions and then imports all observation identities before validating their references. A conflicting schema, reference or existing attachment rejects the archive transaction rather than silently dropping metadata. Importing the same archive is idempotent. Transfer requires installations supporting the extension contract. This is archive-based transfer, not continuous cross-installation replication or distributed locking; no new synchronization service is introduced.

The database migration adds generic registry and field tables, lookup and uniqueness indexes. The original observation content and identifiers are not rewritten.
