-- What a task may change, as assign_task registers it (owned by internal/agents): a JSON array of paths
-- relative to the root of the repository, [] when it changes nothing, NULL when nobody said.
ALTER TABLE tasks ADD COLUMN writes TEXT;
