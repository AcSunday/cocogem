CREATE TABLE skill_blobs(
    digest TEXT PRIMARY KEY,
    content TEXT NOT NULL,
    bytes INTEGER NOT NULL CHECK(bytes >= 0),
    created_at TEXT NOT NULL
);

CREATE TABLE skill_versions(
    skill_id TEXT NOT NULL,
    version TEXT NOT NULL,
    source TEXT NOT NULL CHECK(source IN ('builtin','user','project')),
    official_digest TEXT NOT NULL,
    body TEXT NOT NULL CHECK(json_valid(body)),
    created_at TEXT NOT NULL,
    PRIMARY KEY(skill_id, version)
);

CREATE TABLE skill_bundles(
    bundle_digest TEXT PRIMARY KEY,
    snapshot_hash TEXT NOT NULL,
    bootstrap_digest TEXT NOT NULL,
    shared_digest TEXT NOT NULL,
    body TEXT NOT NULL CHECK(json_valid(body)),
    created_at TEXT NOT NULL
);

CREATE TABLE run_skill_bindings(
    run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    chain_root_run_id TEXT NOT NULL,
    parent_run_id TEXT NOT NULL,
    bundle_digest TEXT NOT NULL REFERENCES skill_bundles(bundle_digest),
    created_at TEXT NOT NULL
);

CREATE INDEX run_skill_bindings_chain ON run_skill_bindings(chain_root_run_id);
CREATE INDEX run_skill_bindings_bundle ON run_skill_bindings(bundle_digest);
