ALTER TABLE workspace_learning_settings ADD COLUMN reflection_enabled INTEGER NOT NULL DEFAULT 0 CHECK(reflection_enabled IN (0,1));
ALTER TABLE workspace_learning_settings ADD COLUMN reflection_daily_budget INTEGER NOT NULL DEFAULT 6 CHECK(reflection_daily_budget >= 0 AND reflection_daily_budget <= 100);

CREATE TABLE learning_jobs(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 trigger_type TEXT NOT NULL CHECK(trigger_type IN ('user_correction','rework_to_pass','repeated_failure')),
 dedupe_key TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('queued','running','succeeded','skipped','aborted','failed')),
 attempts INTEGER NOT NULL DEFAULT 0,
 lease_owner TEXT NOT NULL DEFAULT '',
 lease_epoch INTEGER NOT NULL DEFAULT 0,
 lease_expires_at TEXT NOT NULL DEFAULT '',
 memory_id TEXT NOT NULL DEFAULT '',
 last_error TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 finished_at TEXT NOT NULL DEFAULT '',
 payload TEXT NOT NULL CHECK(json_valid(payload)),
 UNIQUE(workspace_id, dedupe_key)
);
CREATE INDEX learning_jobs_queue ON learning_jobs(status, lease_expires_at, created_at);
CREATE INDEX learning_jobs_workspace ON learning_jobs(workspace_id, created_at DESC, id);

CREATE TABLE eval_suites(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 name TEXT NOT NULL,
 version INTEGER NOT NULL CHECK(version > 0),
 digest TEXT NOT NULL,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 body TEXT NOT NULL CHECK(json_valid(body))
);
CREATE INDEX eval_suites_workspace ON eval_suites(workspace_id, updated_at DESC, id);

CREATE TABLE eval_batches(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 suite_id TEXT NOT NULL REFERENCES eval_suites(id) ON DELETE CASCADE,
 suite_digest TEXT NOT NULL,
 generation INTEGER NOT NULL CHECK(generation > 0),
 state TEXT NOT NULL CHECK(state IN ('queued','running','succeeded','failed','canceled','incomplete')),
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 body TEXT NOT NULL CHECK(json_valid(body))
);
CREATE INDEX eval_batches_workspace ON eval_batches(workspace_id, created_at DESC, id);
CREATE UNIQUE INDEX eval_batches_one_active ON eval_batches(workspace_id) WHERE state IN ('queued','running');

CREATE TABLE eval_assignments(
 batch_id TEXT NOT NULL REFERENCES eval_batches(id) ON DELETE CASCADE,
 case_id TEXT NOT NULL,
 position INTEGER NOT NULL,
 body TEXT NOT NULL CHECK(json_valid(body)),
 PRIMARY KEY(batch_id, case_id),
 UNIQUE(batch_id, position)
);

CREATE TABLE eval_requests(
 workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 request_digest TEXT NOT NULL,
 batch_id TEXT NOT NULL REFERENCES eval_batches(id) ON DELETE CASCADE,
 PRIMARY KEY(workspace_id, request_id)
);
