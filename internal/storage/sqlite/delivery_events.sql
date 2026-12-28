CREATE INDEX IF NOT EXISTS task_automation_due ON tasks(updated_at,id) WHERE status='ready'
 AND json_extract(body,'$.automation.phase') IN ('checking','waiting_checks','publishing','verifying');
CREATE INDEX IF NOT EXISTS task_family ON tasks(root_task_id,id);
-- Only current research runs need a count. Never scan source bodies
-- belonging to other workspaces or earlier runs to render the board.
CREATE INDEX sources_run ON sources(run_id, thread_id);
CREATE TABLE result_events(
    cursor INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id TEXT NOT NULL UNIQUE,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    thread_id TEXT REFERENCES threads(id) ON DELETE CASCADE,
    task_id TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    body TEXT NOT NULL CHECK(json_valid(body))
);
CREATE INDEX result_events_workspace ON result_events(workspace_id, cursor);
CREATE INDEX result_events_thread ON result_events(thread_id);
CREATE INDEX result_events_task ON result_events(task_id, type, cursor);
ALTER TABLE notifications ADD COLUMN event_id TEXT REFERENCES result_events(event_id) ON DELETE CASCADE;
