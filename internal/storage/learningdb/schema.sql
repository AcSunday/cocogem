CREATE TABLE IF NOT EXISTS file_index(
    path TEXT PRIMARY KEY,
    mtime_ns INTEGER NOT NULL,
    size INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    entry_id TEXT NOT NULL DEFAULT '',
    entry_type TEXT NOT NULL DEFAULT '',
    scope TEXT NOT NULL DEFAULT '',
    workspace_id TEXT NOT NULL DEFAULT '',
    skill_id TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL DEFAULT '',
    hints TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '',
    activation TEXT NOT NULL DEFAULT '',
    pinned INTEGER NOT NULL DEFAULT 0,
    origin TEXT NOT NULL DEFAULT '',
    source_thread_id TEXT NOT NULL DEFAULT '',
    source_message_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT '',
    last_verified_at TEXT NOT NULL DEFAULT '',
    stats_known INTEGER NOT NULL DEFAULT 0,
    presented_count INTEGER,
    applied_count INTEGER,
    recurrence_count INTEGER NOT NULL DEFAULT 0,
    superseded_by TEXT NOT NULL DEFAULT '',
    supersedes TEXT NOT NULL DEFAULT '',
    dormant_key TEXT NOT NULL DEFAULT '',
    dormant_reason TEXT NOT NULL DEFAULT '',
    parse_error TEXT NOT NULL DEFAULT '',
    indexed_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_file_index_entry_id ON file_index(entry_id);
CREATE INDEX IF NOT EXISTS idx_file_index_scope_ws ON file_index(entry_type, scope, workspace_id, status);
CREATE INDEX IF NOT EXISTS idx_file_index_dormant ON file_index(dormant_key) WHERE dormant_key <> '';

CREATE VIRTUAL TABLE IF NOT EXISTS entries_fts USING fts5(
    entry_id UNINDEXED,
    title,
    body,
    hints,
    tokenize='trigram'
);

CREATE TABLE IF NOT EXISTS entry_vectors(
    entry_id TEXT PRIMARY KEY,
    content_sha256 TEXT NOT NULL,
    model_id TEXT NOT NULL,
    dim INTEGER NOT NULL,
    vector BLOB NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS embedding_meta(
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS learning_jobs(
    id TEXT PRIMARY KEY,
    dedupe_key TEXT NOT NULL UNIQUE,
    trigger_type TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    thread_id TEXT NOT NULL DEFAULT '',
    message_id TEXT NOT NULL DEFAULT '',
    run_id TEXT NOT NULL DEFAULT '',
    task_id TEXT NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL,
    status TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    tokens_used INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_learning_jobs_status ON learning_jobs(status, created_at);
CREATE INDEX IF NOT EXISTS idx_learning_jobs_ws ON learning_jobs(workspace_id);

CREATE TABLE IF NOT EXISTS learning_usage_daily(
    day TEXT PRIMARY KEY,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    runs_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS usage_events(
    id TEXT PRIMARY KEY,
    entry_id TEXT NOT NULL,
    run_id TEXT NOT NULL DEFAULT '',
    step_id TEXT NOT NULL DEFAULT '',
    message_id TEXT NOT NULL DEFAULT '',
    event_type TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_usage_events_entry ON usage_events(entry_id, event_type);
CREATE INDEX IF NOT EXISTS idx_usage_events_run_step ON usage_events(run_id, step_id);
CREATE INDEX IF NOT EXISTS idx_usage_events_created ON usage_events(created_at);
