CREATE TABLE attempt_inputs(
    attempt_id TEXT PRIMARY KEY REFERENCES attempts(id) ON DELETE CASCADE,
    plan_digest TEXT NOT NULL,
    template_ref TEXT NOT NULL,
    policy_digest TEXT NOT NULL,
    dispatch_state TEXT NOT NULL,
    body TEXT NOT NULL CHECK(json_valid(body))
);

CREATE TABLE outcome_facts(
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    source_id TEXT NOT NULL,
    subject_digest TEXT NOT NULL,
    body TEXT NOT NULL CHECK(json_valid(body)),
    PRIMARY KEY(run_id,kind,source_id,subject_digest)
);
