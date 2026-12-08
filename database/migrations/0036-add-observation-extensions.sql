CREATE TABLE extension_schemas (
    namespace TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version > 0),
    definition TEXT NOT NULL,
    PRIMARY KEY (namespace, version)
);

CREATE TABLE observation_extension_fields (
    observation_id INTEGER NOT NULL REFERENCES observations(id) ON DELETE CASCADE,
    namespace TEXT NOT NULL,
    version INTEGER NOT NULL,
    field_name TEXT NOT NULL,
    field_value TEXT NOT NULL,
    is_indexed INTEGER NOT NULL CHECK (is_indexed IN (0, 1)),
    is_unique INTEGER NOT NULL CHECK (is_unique IN (0, 1) AND is_unique <= is_indexed),
    PRIMARY KEY (observation_id, namespace, field_name),
    FOREIGN KEY (namespace, version) REFERENCES extension_schemas(namespace, version)
);

CREATE INDEX idx_observation_extension_lookup
ON observation_extension_fields(namespace, version, field_name, field_value, observation_id)
WHERE is_indexed = 1;

CREATE UNIQUE INDEX idx_observation_extension_unique
ON observation_extension_fields(namespace, field_name, field_value)
WHERE is_unique = 1;
