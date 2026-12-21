package engine

import (
	"context"
	"github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"path/filepath"
	"testing"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/app/usagesvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	// TestContextOverflowSealsTheNativeSession is the A28 regression: an
	// overflowing native context is retired for good, so the fresh continuation can
	// never resume the exact session that overflowed, while the sealed row and its
	// exposure evidence stay readable.
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
)

func TestContextOverflowSealsTheNativeSession(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "answer"}})
	attachSessionTask(t, db, &run)
	service := tasksvc.New(db, nil)
	if _, err := setGlobalMode(t, db, service, domperm.ExecutionFullAccess); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		return service.Perms().EnsureRunAuthorization(tx, &current, "overflow-source")
	}); err != nil {
		t.Fatal(err)
	}
	// First attempt acknowledges a resumable native session, then overflows.
	var openings []string
	runner := &testRunner{run: func(ctx context.Context, request contract.Request, call int, _ contract.Execute, observe contract.Observe) error {
		openings = append(openings, request.SessionMode)
		if call == 1 {
			if err := observe("native_session", map[string]any{"session_id": "session-overflowing", "mode": "fresh"}); err != nil {
				return err
			}
			return &adapter.Failure{Kind: adapter.FailureContextOverflow, Reason: "context overflow"}
		}
		if request.SessionMode == "resume" {
			t.Errorf("a fresh continuation resumed the sealed session: %+v", request)
		}
		if err := observe("native_session", map[string]any{"session_id": "session-replacement", "mode": "fresh"}); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "continued in a fresh session"})
	}}
	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}}
	cancel, wait := startEngine(t, &engine)
	defer wait()
	awaitRun(t, db, run.ID)
	if _, err := engine.Resume(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	got := awaitRun(t, db, run.ID)
	_ = cancel
	if got.Status != "succeeded" {
		t.Fatalf("fresh continuation did not succeed: %+v", got)
	}
	if len(openings) < 2 || openings[0] != "fresh" || openings[1] != "fresh" {
		t.Fatalf("continuation did not open a fresh session: %v", openings)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		sessions, err := tx.Sessions(tx.ResolveContinuityScope(run.ThreadID, run.TaskID))
		if err != nil {
			return err
		}
		var sealed, replacement *domexec.ExecutionSession
		for index := range sessions {
			switch sessions[index].NativeSessionID {
			case "session-overflowing":
				sealed = &sessions[index]
			case "session-replacement":
				replacement = &sessions[index]
			}
		}
		if sealed == nil || sealed.Status != "sealed" {
			t.Fatalf("overflowing session was not sealed: %+v", sessions)
		}
		if replacement == nil {
			t.Fatalf("replacement session was not recorded: %+v", sessions)
		}
		if replacement.Status == "sealed" || sessionReuseEligible(*sealed, sealed.Fingerprint, sealed.VisibilityEpoch) {
			t.Fatalf("sealed session stayed reusable: sealed=%+v replacement=%+v", sealed, replacement)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResumedFailureAutoSealsAndOpensFreshSession(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := tasksvc.New(db, nil)
	if _, err := setGlobalMode(t, db, service, domperm.ExecutionFullAccess); err != nil {
		t.Fatal(err)
	}
	run1 := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "first"}})
	attachSessionTask(t, db, &run1)

	brokenSessionID := "11111111-1111-4111-8111-111111111111"
	freshSessionID := "22222222-2222-4222-8222-222222222222"
	var call int
	var modes []string
	runner := nativeRunnerFunc(func(_ context.Context, request contract.Request, _ contract.Execute, observe contract.Observe) error {
		call++
		modes = append(modes, request.SessionMode)
		if err := observe("native_adapter", map[string]any{"executor": "claude", "version": "2.1.318", "identity": "claude-v1", "adapter": "claude-stream-json"}); err != nil {
			return err
		}
		if err := observe("native_process", map[string]any{"pid": 100 + call, "pgid": 100 + call, "start": "now", "executable": "/bin/claude"}); err != nil {
			return err
		}
		if call == 1 {
			if err := observe("native_session", map[string]any{"session_id": brokenSessionID, "mode": request.SessionMode}); err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "first turn ok"})
		}
		if call == 2 {
			if err := observe("native_session", map[string]any{"session_id": brokenSessionID, "mode": request.SessionMode}); err != nil {
				return err
			}
			if err := observe("usage", map[string]any{"known": true, "input_tokens": 7, "output_tokens": 2, "cost_known": true, "reported_cost_usd": 0.25}); err != nil {
				return err
			}
			return &adapter.Failure{Kind: adapter.FailureProtocol, Reason: "simulated protocol failure on resumed session"}
		}
		if err := observe("native_session", map[string]any{"session_id": freshSessionID, "mode": request.SessionMode}); err != nil {
			return err
		}
		for range 2 {
			if err := observe("usage", map[string]any{"known": true, "input_tokens": 11, "output_tokens": 4, "cost_known": true, "reported_cost_usd": 0.5}); err != nil {
				return err
			}
		}
		return observe("text", map[string]any{"text": "recovered in fresh session"})
	})
	checker := sessionChecker{
		adapter:    contract.AdapterInfo{ID: "claude", Supported: true, Installed: true, Version: "2.1.318", Identity: "claude-v1", Adapter: "claude-stream-json", Capabilities: []string{"stream_json", "managed_session", "session_resume_ack=supported"}},
		connection: contract.ConnectionInfo{ResolvedModel: "claude-actual", Identity: "claude-provider"},
	}
	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Adapters: checker}
	cancel, wait := startEngine(t, &engine)
	defer func() {
		cancel()
		wait()
	}()
	if got := awaitRun(t, db, run1.ID); got.Status != "succeeded" {
		t.Fatalf("initial run failed: %+v", got)
	}

	run2 := run1
	run2.ID = domid.NewID()
	run2.Status = "queued"
	run2.Error = ""
	run2.FailureKind = ""
	run2.CreatedAt = domid.Now()
	run2.StartedAt = ""
	run2.FinishedAt = ""
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := service.Perms().EnsureRunAuthorization(tx, &run2, "seal-source-2"); err != nil {
			return err
		}
		if err := tx.InsertRun(run2, domid.NewID(), "seal-resume-hash"); err != nil {
			return err
		}
		return tx.SaveStep(domexec.Step{ID: domid.NewID(), RunID: run2.ID, AgentID: run2.Agents[0].ID, AgentName: run2.Agents[0].DisplayName, Role: "responder", Instruction: "resume and recover", Status: "pending"})
	}); err != nil {
		t.Fatal(err)
	}

	got := awaitRun(t, db, run2.ID)
	if got.Status != "succeeded" {
		t.Fatalf("resumed run failed after auto-seal: status=%s err=%s modes=%v", got.Status, got.Error, modes)
	}
	if len(modes) != 3 || modes[0] != "fresh" || modes[1] != "resume" || modes[2] != "fresh" {
		t.Fatalf("observed session modes = %v, want [fresh resume fresh]", modes)
	}
	trace, err := usagesvc.New(db).Trajectory(t.Context(), run2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if trace.Usage.Attempts != 1 || trace.Usage.CostKnown != 1 || trace.Usage.ReportedCostUSD != 0.75 {
		t.Errorf("expected both dispatch costs once: %+v", trace.Usage)
	}
	if a := trace.Steps[0].Attempts[0]; a.InputTokens != 18 || a.OutputTokens != 6 || a.ReportedCostUSD != 0.75 {
		t.Errorf("dispatch totals: %+v", a)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		inputs, err := tx.AttemptInputs(run2.ID)
		if err != nil {
			return err
		}
		if len(inputs) != 1 || len(inputs[0].Dispatches) != 2 {
			t.Fatalf("resume dispatch evidence: %+v", inputs)
		}
		first, second := inputs[0].Dispatches[0], inputs[0].Dispatches[1]
		if first.SessionMode != "resume" || first.State != "unknown" || second.SessionMode != "fresh" || second.State != "submitted" || first.RequestDigest == second.RequestDigest {
			t.Fatalf("dispatches: %+v", inputs[0].Dispatches)
		}
		if first.Result != "failed" || first.FailureKind != string(adapter.FailureProtocol) || first.ReportedCostUSD != 0.25 || first.FinishedAt == "" ||
			second.Result != "succeeded" || second.FailureKind != "" || second.ReportedCostUSD != 0.5 || second.FinishedAt == "" {
			t.Fatalf("dispatch results: %+v", inputs[0].Dispatches)
		}
		attempts, err := tx.Attempts(run2.ID)
		if err != nil {
			return err
		}
		if len(attempts) != 1 || attempts[0].InputTokens != 11 || attempts[0].ReportedCostUSD != 0.5 {
			t.Fatalf("observation changed original accounting: %+v", attempts)
		}
		sessions, err := tx.Sessions(tx.ResolveContinuityScope(run2.ThreadID, run2.TaskID))
		if err != nil {
			return err
		}
		var sealed, replacement *domexec.ExecutionSession
		for index := range sessions {
			switch sessions[index].NativeSessionID {
			case brokenSessionID:
				sealed = &sessions[index]
			case freshSessionID:
				replacement = &sessions[index]
			}
		}
		if sealed == nil || sealed.Status != "sealed" {
			t.Fatalf("broken session was not sealed: %+v", sessions)
		}
		if replacement == nil || replacement.Status != "active" || replacement.Acknowledgement != "fresh_acknowledged" {
			t.Fatalf("replacement session was not fresh_acknowledged active: %+v", replacement)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
