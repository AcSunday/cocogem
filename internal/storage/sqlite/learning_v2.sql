CREATE TABLE memories(
 id TEXT PRIMARY KEY,
 workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
 scope_key TEXT NOT NULL,
 kind TEXT NOT NULL,
 topic_key TEXT NOT NULL,
 condition_key TEXT NOT NULL,
 claim_key TEXT NOT NULL,
 generation INTEGER NOT NULL CHECK(generation>0),
 latest_rev INTEGER NOT NULL DEFAULT 1,
 current_rev INTEGER,
 pending_rev INTEGER,
 pending_status TEXT,
 approved_generation INTEGER,
 status TEXT NOT NULL,
 frozen INTEGER NOT NULL DEFAULT 0,
 hard INTEGER NOT NULL,
 expires_ns INTEGER NOT NULL,
 updated_ns INTEGER NOT NULL,
 approved_ns INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX memory_topics ON memories(scope_key,kind,topic_key);
CREATE INDEX memory_owner ON memories(workspace_id,updated_ns DESC,id);
CREATE INDEX memory_status ON memories(status,hard,topic_key);

CREATE TABLE memory_revisions(
 memory_id TEXT NOT NULL REFERENCES memories(id) ON DELETE CASCADE,
 rev INTEGER NOT NULL CHECK(rev>0),
 parent_rev INTEGER,
 evidence_grade TEXT NOT NULL,
 payload TEXT NOT NULL CHECK(json_valid(payload)),
 search_hints TEXT NOT NULL,
 digest TEXT NOT NULL,
 dedupe_key TEXT NOT NULL,
 expires_at TEXT NOT NULL,
 author_ref TEXT NOT NULL,
 source_digest TEXT NOT NULL,
 bindings TEXT NOT NULL CHECK(json_valid(bindings)),
 PRIMARY KEY(memory_id,rev)
);
CREATE INDEX memory_dedupe ON memory_revisions(dedupe_key);

CREATE TABLE memory_recipients(
 workspace_id TEXT NOT NULL,
 member_id TEXT NOT NULL,
 memory_id TEXT NOT NULL,
 rev INTEGER NOT NULL,
 PRIMARY KEY(workspace_id,member_id,memory_id,rev),
 FOREIGN KEY(workspace_id,member_id) REFERENCES workspace_members(workspace_id,agent_id) ON DELETE CASCADE,
 FOREIGN KEY(memory_id,rev) REFERENCES memory_revisions(memory_id,rev) ON DELETE CASCADE
);
CREATE INDEX memory_recipient_revision ON memory_recipients(memory_id,rev);

CREATE TABLE learning_refs(
 child_type TEXT NOT NULL,
 child_id TEXT NOT NULL,
 child_rev INTEGER NOT NULL,
 relation TEXT NOT NULL,
 source_type TEXT NOT NULL,
 source_id TEXT NOT NULL,
 source_rev INTEGER NOT NULL,
 digest TEXT NOT NULL,
 scope_key TEXT NOT NULL,
 PRIMARY KEY(child_type,child_id,child_rev,relation,source_type,source_id,source_rev,digest,scope_key)
);
CREATE INDEX learning_by_source ON learning_refs(source_type,source_id,source_rev);
CREATE INDEX memory_refs_by_revision ON learning_refs(child_id,child_rev,child_type);

CREATE TABLE learning_decisions(
 subject_type TEXT NOT NULL,
 subject_id TEXT NOT NULL,
 action TEXT NOT NULL,
 actor TEXT NOT NULL,
 scope_key TEXT NOT NULL,
 request_id TEXT NOT NULL,
 request_digest TEXT NOT NULL,
 expected_generation INTEGER NOT NULL,
 result_rev INTEGER NOT NULL,
 result_generation INTEGER NOT NULL,
 result_status TEXT NOT NULL,
 reason_code TEXT NOT NULL,
 decided_ns INTEGER NOT NULL,
 PRIMARY KEY(actor,scope_key,request_id)
);
CREATE INDEX learning_by_subject ON learning_decisions(subject_type,subject_id,result_rev,result_generation);
CREATE INDEX memory_decision_generation ON learning_decisions(subject_type,subject_id,result_generation);

CREATE TRIGGER memory_remove_history AFTER DELETE ON memories
BEGIN
 DELETE FROM learning_refs WHERE child_type='memory' AND child_id=OLD.id;
 DELETE FROM learning_decisions WHERE subject_type='memory' AND subject_id=OLD.id;
END;

CREATE TABLE memory_queries(
 attempt_id TEXT NOT NULL REFERENCES attempts(id) ON DELETE CASCADE,
 request_key TEXT NOT NULL,
 logical_step TEXT NOT NULL,
 body TEXT NOT NULL CHECK(json_valid(body)),
 PRIMARY KEY(attempt_id,request_key)
);
CREATE INDEX memory_queries_step ON memory_queries(logical_step);

CREATE TABLE memory_uses(
 attempt_id TEXT NOT NULL REFERENCES attempts(id) ON DELETE CASCADE,
 memory_id TEXT NOT NULL,
 rev INTEGER NOT NULL,
 event TEXT NOT NULL,
 call_key TEXT NOT NULL,
 body TEXT NOT NULL CHECK(json_valid(body)),
 PRIMARY KEY(attempt_id,memory_id,rev,event,call_key)
);
CREATE INDEX memory_uses_revision ON memory_uses(memory_id,rev);

CREATE TABLE memory_cleanup(
 memory_id TEXT PRIMARY KEY,
 through_rev INTEGER NOT NULL CHECK(through_rev>0)
);

CREATE TABLE forgotten_memory_sources(
 source_mac TEXT PRIMARY KEY
);

CREATE TABLE forgotten_memories(
 memory_id TEXT PRIMARY KEY,
 scope_key TEXT NOT NULL,
 through_rev INTEGER NOT NULL,
 generation INTEGER NOT NULL
);

CREATE TABLE forgotten_requests(
 request_mac TEXT PRIMARY KEY,
 request_digest TEXT NOT NULL,
 memory_id TEXT NOT NULL,
 action TEXT NOT NULL
);

CREATE TABLE workspace_learning_settings(
 workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
 memory_enabled INTEGER NOT NULL DEFAULT 0 CHECK(memory_enabled IN (0,1)),
 updated_at TEXT NOT NULL
);
