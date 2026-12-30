-- upload_project_asset is gone, and nothing ever read what it stored.
DROP TABLE project_assets;

-- No query used them: list_events matches a prefix, list_tasks takes an optional project.
DROP INDEX idx_events_action;
DROP INDEX idx_tasks_project;
