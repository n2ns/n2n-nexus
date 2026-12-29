-- The data of Mr Six's modules (owned by internal/modules). The host knows no
-- module: a value is any JSON the module put under a key of its own.
CREATE TABLE module_data (
    module TEXT NOT NULL,
    key TEXT NOT NULL,
    value TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (module, key)
);
