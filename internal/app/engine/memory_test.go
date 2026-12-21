package engine

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	appctx "github.com/AcSunday/cocogem/internal/context"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func TestMemorySupplyBudgetsAndRoles(t *testing.T) {
	for _, mode := range []string{"resume", "fresh"} {
		req := contract.Request{SessionMode: mode, Messages: []contract.Message{{Role: "user"}}, ContextSize: 256}
		p := &memorysvc.Plan{Block: appctx.MemoryBlock{Required: "Constraint", Optional: strings.Repeat("可选", 500)}}
		ok, err := includeMemory(&req, p)
		if err != nil || ok || !strings.Contains(req.StepTail, "Constraint") || strings.Contains(req.StepTail, "可选") {
			t.Fatalf("%s: %s %v", mode, req.StepTail, err)
		}
		encoded, _ := json.Marshal(req.Messages)
		if strings.Contains(string(encoded), "Constraint") != (mode == "fresh") {
			t.Fatal("incorrect dispatch channel")
		}
		p.Block.Required = strings.Repeat("必需", 1000)
		if _, err := includeMemory(&req, p); err == nil {
			t.Fatal("lost required constraint")
		}
	}
	for _, st := range []execution.Step{{ReadOnly: true}, {Role: "reviewer"}, {BlindBatchID: "sealed"}, {Audience: "private"}} {
		for _, def := range memoryTools(execution.Run{}, st, false) {
			if def.Name == "propose_memory" || st.BlindBatchID != "" || strings.Contains(def.Description, "_shared") {
				t.Fatal("invalid tool", def)
			}
		}
	}
}

func TestMemoryBlindStepPreservesCurrentContext(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "trial.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := seedRun(t, db)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SetWorkspaceMemoryEnabled(run.WorkspaceID, true)
	}); err != nil {
		t.Fatal(err)
	}
	run.Status = "running"
	e := &Engine{Store: db, Memory: memorysvc.New(db), AllowedModels: []string{"test"}}
	err = db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		step := steps[0]
		step.BlindBatchID = "independent"
		step.Audience = "blind"
		step.Status = "running"
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		a := execution.Attempt{ID: id.NewID(), RunID: run.ID, StepID: step.ID, Number: 1, Status: "running", StartedAt: id.Now()}
		if err := tx.SaveAttempt(a); err != nil {
			return err
		}
		plan, err := e.planMemory(tx, run, step, a, nil)
		if err != nil {
			return err
		}
		rt := &stepRuntime{engine: e, run: run, step: step, memory: plan}
		if err := rt.validateMemory(tx, "read_context"); err != nil {
			return err
		}
		if rt.validateMemory(tx, "search_memory") == nil || rt.validateMemory(tx, "propose_memory") == nil {
			t.Fatal("blind review gained memory tools")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMemoryRealStepInvokesScopedLookups(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := seedRun(t, db)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SetWorkspaceMemoryEnabled(run.WorkspaceID, true)
	}); err != nil {
		t.Fatal(err)
	}
	svc := memorysvc.New(db)
	p := memory.Proposal{RequestID: id.NewID(), Scope: "member", MemberID: run.Agents[0].ID, Topic: "导出中文乱码", Kind: "experience", Body: "csv-marker", Hints: []string{"UTF-8", "BOM"}}
	e, err := svc.Propose(t.Context(), run.WorkspaceID, p)
	if err != nil {
		t.Fatal(err)
	}
	decide := func(action string) {
		t.Helper()
		e, err = svc.Decide(t.Context(), e.ID, e.Generation, memory.Decision{Action: action, RequestID: id.NewID(), Digest: e.Digest, Revision: e.Revision})
		if err != nil {
			t.Fatal(err)
		}
	}
	decide("approve")
	ref := appctx.MemoryRef(e)
	calls := 0
	eng := Engine{Store: db, Memory: svc, AllowedModels: []string{"test"}, Web: testutil.Web{}, Runners: map[string]contract.Runner{
		"": nativeRunnerFunc(func(ctx context.Context, r contract.Request, execute contract.Execute, observe contract.Observe) error {
			calls++
			raw, _ := json.Marshal(r.Messages)
			if strings.Contains(string(raw), "csv-marker") || !slices.ContainsFunc(r.Tools, func(v contract.Tool) bool { return v.Name == "search_memory" }) {
				return errors.New("ordinary chat got automatic recall or no tools")
			}
			for _, test := range []struct {
				name, raw, want string
				deny            bool
			}{
				{"propose_memory", `{"source_message_id":"forged","topic":"x","body":"y","kind":"knowledge","status":"active"}`, "", true},
				{"report_memory_use", `{"ref":"` + ref + `","event":"applied","reason":"answer"}`, "", true},
				{"search_memory", `{"query":"UTF-8","workspace_id":"alternate"}`, "", true},
				{"search_memory", `{"query":"表格打不开"}`, "\"items\":[]", false},
				{"search_memory", `{"query":"UTF-8","kinds":["experience"]}`, ref, false},
				{"read_memory", `{"ref":"` + ref + `"}`, "csv-marker", false},
				{"report_memory_use", `{"ref":"` + ref + `","event":"dismissed","reason":"known"}`, "recorded", false},
				{"search_memory", `{"query":" ＵＴＦ-８  ","kinds":["experience"]}`, "duplicate", false},
				{"read_memory", `{"ref":"` + ref + `"}`, "duplicate", false},
			} {
				out, err := execute(ctx, test.name, json.RawMessage(test.raw))
				if test.deny != (err != nil) || !strings.Contains(out, test.want) {
					t.Errorf("%s: %q wants %q denied=%v err=%v", test.name, out, test.want, test.deny, err)
					return errors.New("MCP mismatch")
				}
			}
			return observe("text", map[string]any{"text": "answer"})
		}),
	}}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	result := awaitRun(t, db, run.ID)
	stop()
	eng.Wait()
	if calls != 1 || result.TaskID != "" || result.Status != "succeeded" {
		t.Fatalf("calls=%d state=%s %s", calls, result.Status, result.Error)
	}
	events, err := svc.Uses(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range events {
		got = append(got, v.Event)
	}
	if !slices.Equal(got, []string{"presented", "read", "dismissed", "outcome_linked"}) {
		t.Fatal(got)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		q, err := tx.MemoryQueries(events[0].StepID)
		if err != nil {
			return err
		}
		if err := svc.CheckThread(tx, run.WorkspaceID, run.ThreadID, run.Agents[1].ID); err == nil {
			t.Fatal("another member inherited exclusive content")
		}
		if err := svc.CheckThread(tx, run.WorkspaceID, run.ThreadID, run.Agents[0].ID); err != nil {
			return err
		}
		if err := (*memorysvc.Service)(nil).CheckThread(tx, run.WorkspaceID, run.ThreadID, run.Agents[0].ID); err == nil {
			t.Fatal("disabling trial revived restricted history")
		}
		if len(q) != 5 || q[1].Parent != q[0].Key || q[1].Version == "" || q[0].Tokens == 0 || q[3].Stop != "duplicate" {
			t.Fatal(q)
		}
		rows, err := tx.RunMemoryUses(run.ID)
		b, _ := json.Marshal([]any{q, rows})
		if strings.Contains(string(b), p.Body) || strings.Contains(string(b), "UTF-8") {
			t.Fatal("trace copied memory")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	decide("revoke")
	if got, err := svc.Uses(t.Context(), run.ID); err != nil || len(got) != 0 {
		t.Fatalf("replayed revoked content: %v %v", got, err)
	}
}

func TestMemoryActiveTurnPreservesSessionAndRevocationSealsIt(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "cache.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run1 := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "developer", Instruction: "check csv export"}})
	created := attachSessionTask(t, db, &run1)
	service := tasksvc.New(db, nil)
	if _, err := setGlobalMode(t, db, service, domperm.ExecutionFullAccess); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SetWorkspaceMemoryEnabled(run1.WorkspaceID, true); err != nil {
			return err
		}
		current, err := tx.Run(run1.ID)
		if err != nil {
			return err
		}
		agent := current.Agents[0]
		agent.Executor = "codex"
		current.Agents[0] = agent
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		if err := service.Perms().EnsureRunAuthorization(tx, &current, "full-access-choice"); err != nil {
			return err
		}
		manifest, err := service.PrepareContextInTx(tx, current.TaskID, current.TaskRevision, tasksvc.ContextHostInput(current))
		if err != nil {
			return err
		}
		current.ContextRef = manifest.ID
		run1 = current
		return tx.SaveRun(current)
	}); err != nil {
		t.Fatal(err)
	}
	svc := memorysvc.New(db)
	p := memory.Proposal{RequestID: id.NewID(), Scope: "workspace", Kind: "experience", Topic: "导出中文乱码", Body: "csv-bom-marker", Hints: []string{"csv", "utf8"}}
	entry, err := svc.Propose(t.Context(), run1.WorkspaceID, p)
	if err != nil {
		t.Fatal(err)
	}
	entry, err = svc.Decide(t.Context(), entry.ID, entry.Generation, memory.Decision{Action: "approve", RequestID: id.NewID(), Digest: entry.Digest, Revision: entry.Revision})
	if err != nil {
		t.Fatal(err)
	}
	var sessionModes []string
	var sessionID string
	const nativeID = "11111111-1111-4111-8111-111111111111"
	eng := Engine{Store: db, Memory: svc, AllowedModels: []string{"test"}, Web: testutil.Web{}, Adapters: sessionChecker{
		adapter: contract.AdapterInfo{
			ID:           "codex",
			Supported:    true,
			Installed:    true,
			Version:      "1.0.0",
			Identity:     "codex-v1",
			Adapter:      "codex-app-server",
			Capabilities: []string{"stream_json", "managed_session", "session_resume_ack=supported"},
		},
		connection: contract.ConnectionInfo{ResolvedModel: "test", Identity: "codex-provider"},
	}, Runners: map[string]contract.Runner{
		"codex": nativeRunnerFunc(func(ctx context.Context, r contract.Request, execute contract.Execute, observe contract.Observe) error {
			sessionModes = append(sessionModes, r.SessionMode)
			if err := observe("native_session", map[string]any{"session_id": nativeID, "mode": r.SessionMode}); err != nil {
				return err
			}
			if len(sessionModes) == 1 {
				if _, err := execute(ctx, "read_memory", json.RawMessage(`{"ref":"`+appctx.MemoryRef(entry)+`"}`)); err != nil {
					return err
				}
			}
			return observe("text", map[string]any{"text": "ok"})
		}),
	}}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	done1 := awaitRun(t, db, run1.ID)
	if done1.Status != "succeeded" {
		t.Fatalf("run1 failed: %s", done1.Error)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		scopeID := tx.ResolveContinuityScope(run1.ThreadID, run1.TaskID)
		sessions, err := tx.Sessions(scopeID)
		if err != nil || len(sessions) != 1 {
			return errors.New("expected 1 managed session")
		}
		if sessions[0].Status == "sealed" || sessions[0].NativeSessionID != nativeID {
			t.Fatalf("active memory turn sealed session prematurely: %+v", sessions[0])
		}
		sessionID = sessions[0].ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Add a second unrelated active memory so follow-up optional recall differs,
	// proving volatile optional hits do not invalidate session continuity.
	extra, err := svc.Propose(t.Context(), run1.WorkspaceID, memory.Proposal{RequestID: id.NewID(), Scope: "workspace", Kind: "experience", Topic: "报表编码", Body: "report-utf8-marker", Hints: []string{"报表", "编码"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Decide(t.Context(), extra.ID, extra.Generation, memory.Decision{Action: "approve", RequestID: id.NewID(), Digest: extra.Digest, Revision: extra.Revision}); err != nil {
		t.Fatal(err)
	}
	run2 := run1
	run2.ID = id.NewID()
	run2.Status = "queued"
	run2.CreatedAt = id.Now()
	run2.StartedAt, run2.FinishedAt = "", ""
	run2.Input.Message = "继续检查上一轮 报表编码 的结论"
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := service.Perms().EnsureRunAuthorization(tx, &run2, "resume-source"); err != nil {
			return err
		}
		manifest, err := service.PrepareContextInTx(tx, run2.TaskID, run2.TaskRevision, tasksvc.ContextHostInput(run2))
		if err != nil {
			return err
		}
		run2.ContextRef = manifest.ID
		run2.InputDigest = tasksvc.ContextInputDigest(created, manifest, "resume-source", run2.Input)
		if err := tx.InsertRun(run2, "followup-"+run2.ID, "hash-2"); err != nil {
			return err
		}
		return tx.SaveStep(execution.Step{ID: "mem-followup-step", RunID: run2.ID, AgentID: run1.Agents[0].ID, AgentName: run1.Agents[0].DisplayName, Role: "developer", Instruction: "继续检查上一轮 报表编码 的结论", Status: "pending"})
	}); err != nil {
		t.Fatal(err)
	}
	done2 := awaitRun(t, db, run2.ID)
	if done2.Status != "succeeded" {
		t.Fatalf("run2 failed: %s", done2.Error)
	}
	if !slices.Equal(sessionModes, []string{"fresh", "resume"}) {
		t.Fatalf("expected [fresh resume] for active memory turns, got %v", sessionModes)
	}
	// Revoking the memory must immediately seal the affected managed session.
	if _, err := svc.Decide(t.Context(), entry.ID, entry.Generation, memory.Decision{Action: "revoke", RequestID: id.NewID(), Digest: entry.Digest, Revision: entry.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		sessions, err := tx.Sessions(tx.ResolveContinuityScope(run1.ThreadID, run1.TaskID))
		if err != nil {
			return err
		}
		for _, s := range sessions {
			if s.ID == sessionID && (s.Status != "sealed" || s.NativeSessionID != "") {
				t.Fatalf("revocation failed to seal affected session: %+v", s)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
