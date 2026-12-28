CREATE TABLE thread_read_state(
    thread_id TEXT PRIMARY KEY REFERENCES threads(id) ON DELETE CASCADE,
    unread INTEGER NOT NULL CHECK(unread IN (0,1)),
    updated_at TEXT NOT NULL
);

CREATE TABLE notifications(
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK(kind IN ('info','warn','ok','gem','cat')),
    title TEXT NOT NULL,
    detail TEXT NOT NULL,
    source TEXT NOT NULL,
    workspace_id TEXT NOT NULL DEFAULT '',
    thread_id TEXT NOT NULL DEFAULT '',
    task_id TEXT NOT NULL DEFAULT '',
    action_label TEXT NOT NULL DEFAULT '',
    read INTEGER NOT NULL CHECK(read IN (0,1)) DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE INDEX notifications_created_at ON notifications(created_at DESC, id DESC);
CREATE INDEX notifications_unread ON notifications(read, created_at DESC);
