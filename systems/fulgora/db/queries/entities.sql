-- name: UpsertEntity :exec
INSERT INTO entities (source, entity_id, croid, created_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (source, entity_id) DO UPDATE SET croid = excluded.croid;

-- name: ListEntities :many
SELECT entity_id, croid FROM entities WHERE source = ?;