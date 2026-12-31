CREATE TABLE IF NOT EXISTS datasets (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    source       TEXT    NOT NULL,
    version      TEXT    NOT NULL,
    collected_at TEXT    NOT NULL,
    initial_input TEXT   NOT NULL,
    output       TEXT    NOT NULL,
    croid        TEXT,
    UNIQUE (source, version)
);

CREATE TABLE IF NOT EXISTS latest (
    source     TEXT    PRIMARY KEY,
    version    TEXT    NOT NULL,
    dataset_id INTEGER NOT NULL REFERENCES datasets (id)
);

CREATE TABLE IF NOT EXISTS entities (
    source     TEXT    NOT NULL,
    entity_id  TEXT    NOT NULL,
    croid      TEXT    NOT NULL,
    created_at TEXT    NOT NULL,
    PRIMARY KEY (source, entity_id)
);
