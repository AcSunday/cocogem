package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/session"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func parseDeltaFromRequest(t *testing.T, req contract.Request) session.DeltaPayload {
	t.Helper()
	if len(req.Messages) == 0 || len(req.Messages[0].Content) == 0 {
		t.Fatalf("empty resumed request messages: %+v", req)
	}
	text := req.Messages[0].Content[0].Text
	_, raw, ok := strings.Cut(text, "\n")
	if !ok {
		t.Fatalf("resumed request missing newline delimiter: %q", text)
	}
	// Strip any trailing handoff text appended after the delta JSON on relay/continuation steps.
	if idx := strings.Index(raw, "\n\nExact upstream handoff"); idx >= 0 {
		raw = raw[:idx]
	}
	var payload session.DeltaPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("unmarshal session_delta/v1: %v\nraw=%s", err, raw)
	}
	return payload
}

func managedSessionAdapter() sessionChecker {
	return sessionChecker{
		adapter: contract.AdapterInfo{
			ID:           "claude",
			Supported:    true,
			Installed:    true,
			Version:      "2.1.337",
			Identity:     "claude-blind-test",
			Adapter:      "claude-stream-json",
			Capabilities: []string{"stream_json", "managed_session", "session_resume_ack=supported"},
		},
		connection: contract.ConnectionInfo{
			ResolvedModel: "claude-fixture",
			Identity:      "claude-conn",
		},
	}
}

func TestBlindParallelResearchZeroLeakAcrossFreshResumeRetryAndUnseal(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ws := domws.Workspace{ID: domid.NewID(), Name: "blind-research", Revision: 1}
	catA := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "猫猫A", Handle: "cata", Executor: "claude", Model: "default", Revision: 1}
	catB := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "猫猫B", Handle: "catb", Executor: "claude", Model: "default", Revision: 1}
	catC := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "猫猫C", Handle: "catc", Executor: "claude", Model: "default", Revision: 1}
	th := domconv.Thread{
		ID:            domid.NewID(),
		WorkspaceID:   ws.ID,
		Title:         "盲研测试群",
		AgentIDs:      []string{catA.ID, catB.ID, catC.ID},
		CoordinatorID: catA.ID,
		Revision:      1,
		UpdatedAt:     domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		for _, fn := range []func() error{
			func() error { return tx.SaveWorkspace(ws) },
			func() error { return tx.SaveAgent(catA) },
			func() error { return tx.SaveAgent(catB) },
			func() error { return tx.SaveAgent(catC) },
			func() error { return tx.SaveThread(th) },
		} {
			if err := fn(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	nativeIDs := map[string]string{
		catA.Handle: "11111111-1111-4111-8111-111111111111",
		catB.Handle: "22222222-2222-4222-8222-222222222222",
		catC.Handle: "33333333-3333-4333-8333-333333333333",
	}

	var mu sync.Mutex
	phase := "warmup"
	catADone := make(chan struct{})
	var catADoneOnce sync.Once
	var blindMsgAID, blindStepAID, blindSrcAID string
	var postUnsealSeenByA, postUnsealSeenByB []string
	catBSessionRefs := []string{}
	catASessionRefs := []string{}
	checkedToolsInBlind := map[string]bool{}

	memberHandle := func(system string) string {
		for _, h := range []string{catA.Handle, catB.Handle, catC.Handle} {
			if strings.Contains(system, "(@"+h+")") {
				return h
			}
		}
		return ""
	}

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		handle := memberHandle(req.System)
		if err := observe("native_session", map[string]any{"session_id": nativeIDs[handle], "mode": req.SessionMode}); err != nil {
			return err
		}
		mu.Lock()
		curPhase := phase
		mu.Unlock()

		switch curPhase {
		case "warmup":
			return observe("text", map[string]any{"text": "热身完毕:" + handle})

		case "blind_run1":
			if handle == catA.Handle {
				if req.SessionMode != "resume" {
					return fmt.Errorf("catA expected resume in blind_run1, got %s", req.SessionMode)
				}
				fetched, err := execute(ctx, "fetch_url", json.RawMessage(`{"url":"`+testutil.Sources[0]+`"}`))
				if err != nil {
					return err
				}
				var capResp struct {
					SourceID string `json:"source_id"`
				}
				_ = json.Unmarshal([]byte(fetched), &capResp)
				mu.Lock()
				blindSrcAID = capResp.SourceID
				mu.Unlock()
				if err := observe("text", map[string]any{"text": "SECRET_BLIND_FINDING_A_ONLY"}); err != nil {
					return err
				}
				return nil
			}
			// Wait until CatA has completely settled and persisted its blind message & source.
			<-catADone
			mu.Lock()
			msgAID, stepAID, srcAID := blindMsgAID, blindStepAID, blindSrcAID
			mu.Unlock()
			if handle == catB.Handle && req.SessionMode != "resume" {
				return fmt.Errorf("catB expected resume in blind_run1, got %s", req.SessionMode)
			}
			if handle == catC.Handle && req.SessionMode != "fresh" {
				return fmt.Errorf("catC expected fresh in blind_run1, got %s", req.SessionMode)
			}
			// Check prompt / delta payload for zero leakage.
			promptText := req.Messages[0].Content[0].Text
			if strings.Contains(promptText, "SECRET_BLIND_FINDING_A_ONLY") || (msgAID != "" && strings.Contains(promptText, msgAID)) || (stepAID != "" && strings.Contains(promptText, stepAID)) || (srcAID != "" && strings.Contains(promptText, srcAID)) {
				return fmt.Errorf("%s prompt leaked CatA blind data: %s", handle, promptText)
			}
			// Actively probe all 5 tools against CatA's blind artifacts.
			histOut, err := execute(ctx, "list_history", json.RawMessage(`{}`))
			if err != nil {
				return fmt.Errorf("%s list_history failed: %w", handle, err)
			}
			if strings.Contains(histOut, "SECRET_BLIND_FINDING_A_ONLY") || (msgAID != "" && strings.Contains(histOut, msgAID)) {
				return fmt.Errorf("%s list_history leaked CatA blind message: %s", handle, histOut)
			}
			if msgAID != "" {
				if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+msgAID+`"}`)); err == nil {
					return fmt.Errorf("%s read_context unexpectedly allowed sealed CatA message %s", handle, msgAID)
				}
			}
			srcListOut, err := execute(ctx, "list_sources", json.RawMessage(`{}`))
			if err != nil {
				return fmt.Errorf("%s list_sources failed: %w", handle, err)
			}
			if srcAID != "" && strings.Contains(srcListOut, srcAID) {
				return fmt.Errorf("%s list_sources leaked CatA blind source %s: %s", handle, srcAID, srcListOut)
			}
			if srcAID != "" {
				if _, err := execute(ctx, "read_source", json.RawMessage(`{"source_id":"`+srcAID+`"}`)); err == nil {
					return fmt.Errorf("%s read_source unexpectedly allowed sealed CatA source %s", handle, srcAID)
				}
			}
			if stepAID != "" {
				if _, err := execute(ctx, "get_task", json.RawMessage(`{"task_id":"`+stepAID+`"}`)); err == nil {
					return fmt.Errorf("%s get_task unexpectedly allowed sealed CatA step %s", handle, stepAID)
				}
			}
			mu.Lock()
			checkedToolsInBlind[handle] = true
			mu.Unlock()
			if handle == catB.Handle {
				return errors.New("simulated transient failure on CatB")
			}
			return observe("text", map[string]any{"text": "SECRET_BLIND_FINDING_C_ONLY"})

		case "blind_retry_b":
			mu.Lock()
			msgAID, stepAID, srcAID := blindMsgAID, blindStepAID, blindSrcAID
			mu.Unlock()
			if req.SessionMode != "resume" {
				return fmt.Errorf("catB retry expected resume, got %s", req.SessionMode)
			}
			delta := parseDeltaFromRequest(t, req)
			rawDelta, _ := json.Marshal(delta)
			if strings.Contains(string(rawDelta), "SECRET_BLIND_FINDING_A_ONLY") || strings.Contains(string(rawDelta), "SECRET_BLIND_FINDING_C_ONLY") {
				return fmt.Errorf("catB retry delta leaked blind siblings: %s", rawDelta)
			}
			if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+msgAID+`"}`)); err == nil {
				return errors.New("catB retry read_context unexpectedly read still-sealed CatA message")
			}
			if _, err := execute(ctx, "read_source", json.RawMessage(`{"source_id":"`+srcAID+`"}`)); err == nil {
				return errors.New("catB retry read_source unexpectedly read still-sealed CatA source")
			}
			if _, err := execute(ctx, "get_task", json.RawMessage(`{"task_id":"`+stepAID+`"}`)); err == nil {
				return errors.New("catB retry get_task unexpectedly read CatA step")
			}
			return observe("text", map[string]any{"text": "SECRET_BLIND_FINDING_B_REPAIRED"})

		case "post_unseal":
			if req.SessionMode != "resume" {
				return fmt.Errorf("%s expected resume after unseal, got %s", handle, req.SessionMode)
			}
			delta := parseDeltaFromRequest(t, req)
			contents := make([]string, 0, len(delta.NewMessages))
			for _, m := range delta.NewMessages {
				contents = append(contents, m.Content)
			}
			if handle == catA.Handle {
				mu.Lock()
				postUnsealSeenByA = contents
				mu.Unlock()
			} else if handle == catB.Handle {
				mu.Lock()
				postUnsealSeenByB = contents
				msgAID, srcAID := blindMsgAID, blindSrcAID
				mu.Unlock()
				if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+msgAID+`"}`)); err != nil {
					return fmt.Errorf("catB read_context failed after unseal: %w", err)
				}
				if _, err := execute(ctx, "read_source", json.RawMessage(`{"source_id":"`+srcAID+`"}`)); err != nil {
					return fmt.Errorf("catB read_source failed after unseal: %w", err)
				}
			}
			return observe("text", map[string]any{"text": "解封后讨论:" + handle})
		}
		return nil
	})

	adm := admission.New(db, nil, nil, defaultSkillRegistry())
	e := Engine{
		Store:    db,
		Adapters: managedSessionAdapter(),
		Runners:  map[string]contract.Runner{"claude": runner},
		Web:      testutil.Web{},
		Skills:   defaultSkillRegistry(),
	}
	cancel, wait := startEngine(t, &e)
	defer wait()
	defer cancel()

	submitAndWait := func(msg string, targets []string, scope string) domexec.Run {
		run, err := adm.SubmitThreadRun(t.Context(), th.ID, domid.NewID(), domexec.RunInput{
			Message:       msg,
			Targets:       targets,
			ResearchScope: scope,
		}, admission.SubmitOptions{ModelAvailable: true, SearchEnabled: true})
		if err != nil {
			t.Fatalf("submit %q: %v", msg, err)
		}
		return awaitRun(t, db, run.ID)
	}

	// Turn 0: Pre-warm CatA and CatB so they enter blind_run1 in RESUME mode, while CatC enters in FRESH mode.
	warmA := submitAndWait("热身A", []string{catA.ID}, "auto")
	if warmA.Status != "succeeded" {
		t.Fatalf("warmA failed: %+v", warmA)
	}
	warmB := submitAndWait("热身B", []string{catB.ID}, "auto")
	if warmB.Status != "succeeded" {
		t.Fatalf("warmB failed: %+v", warmB)
	}
	catASessionRefs = append(catASessionRefs, loadAttempts(t, db, warmA.ID)[0].ExecutionSessionRef)
	catBSessionRefs = append(catBSessionRefs, loadAttempts(t, db, warmB.ID)[0].ExecutionSessionRef)

	// Turn 1: Parallel blind research @CatA @CatB @CatC.
	mu.Lock()
	phase = "blind_run1"
	mu.Unlock()
	run1, err := adm.SubmitThreadRun(t.Context(), th.ID, domid.NewID(), domexec.RunInput{
		Message:       "独立盲研这个方案的利弊",
		Targets:       []string{catA.ID, catB.ID, catC.ID},
		ResearchScope: "auto",
	}, admission.SubmitOptions{ModelAvailable: true, SearchEnabled: true})
	if err != nil {
		t.Fatalf("submit blind_run1: %v", err)
	}

	// Poll until CatA's step succeeds and its blind message is committed, then release CatB & CatC!
	for {
		var ready bool
		_ = db.Read(t.Context(), func(tx *store.Tx) error {
			steps, err := tx.Steps(run1.ID)
			if err != nil {
				return err
			}
			for _, s := range steps {
				if s.AgentID == catA.ID && s.Status == "succeeded" {
					msgs, _ := tx.Messages(th.ID)
					for _, m := range msgs {
						if m.StepID == s.ID && m.Status == "completed" {
							mu.Lock()
							blindStepAID = s.ID
							blindMsgAID = m.ID
							mu.Unlock()
							ready = true
						}
					}
				}
			}
			return nil
		})
		if ready {
			catADoneOnce.Do(func() { close(catADone) })
			break
		}
	}

	settled1 := awaitRun(t, db, run1.ID)
	if settled1.Status != "failed" {
		t.Fatalf("blind_run1 expected failed (CatB failed), got %+v", settled1)
	}
	if !checkedToolsInBlind[catB.Handle] || !checkedToolsInBlind[catC.Handle] {
		t.Fatalf("expected both CatB (resume) and CatC (fresh) to execute tool checks: %+v", checkedToolsInBlind)
	}

	// Batch MUST stay sealed while CatB is failed!
	var failedStepBID string
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(run1.ID)
		if err != nil {
			return err
		}
		for _, s := range steps {
			if s.Audience != domconv.AudienceBlind || s.UnsealedAt != "" {
				t.Fatalf("step should still be sealed blind after partial failure: %+v", s)
			}
			if s.AgentID == catB.ID {
				failedStepBID = s.ID
			}
		}
		msgs, err := tx.Messages(th.ID)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.ID == blindMsgAID && (m.Audience != domconv.AudienceBlind || m.UnsealedAt != "") {
				t.Fatalf("CatA message should still be sealed: %+v", m)
			}
		}
		src, err := tx.Source(blindSrcAID)
		if err != nil {
			return err
		}
		if src.Audience != domconv.AudienceBlind || src.UnsealedAt != "" {
			t.Fatalf("CatA source should still be sealed: %+v", src)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// RetryStep on failed CatB: still blind during retry, then auto-unseals whole batch on success!
	mu.Lock()
	phase = "blind_retry_b"
	mu.Unlock()
	repairRun, err := e.RetryStep(t.Context(), run1.ID, failedStepBID, domid.NewID())
	if err != nil {
		t.Fatalf("RetryStep failed: %v", err)
	}
	settledRepair := awaitRun(t, db, repairRun.ID)
	if settledRepair.Status != "succeeded" {
		t.Fatalf("repairRun failed: %+v", settledRepair)
	}

	// Verify batch is now unsealed AND blind_batch_unsealed event was emitted.
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		msgA, err := tx.MessageMeta(blindMsgAID)
		if err != nil {
			return err
		}
		if !msgA.AudienceMeta().IsUnsealed() {
			t.Fatalf("CatA message was not unsealed after repair: %+v", msgA)
		}
		srcA, err := tx.Source(blindSrcAID)
		if err != nil {
			return err
		}
		if !srcA.AudienceMeta().IsUnsealed() {
			t.Fatalf("CatA source was not unsealed after repair: %+v", srcA)
		}
		events, err := tx.Events(repairRun.ID, 0)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(events, func(ev domconv.Event) bool { return ev.Type == "blind_batch_unsealed" }) {
			t.Fatalf("missing blind_batch_unsealed event on repair run: %+v", events)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Turn 2: Post-unseal discussion! Both CatA and CatB resume their EXACT same ExecutionSession
	// and receive each other's newly unsealed conclusions via session_delta/v1 NewMessages.
	mu.Lock()
	phase = "post_unseal"
	mu.Unlock()
	discussA := submitAndWait("现在大家已解封，猫猫A请点评队友结论", []string{catA.ID}, "auto")
	if discussA.Status != "succeeded" {
		t.Fatalf("discussA failed: %+v", discussA)
	}
	discussB := submitAndWait("猫猫B请点评队友结论", []string{catB.ID}, "auto")
	if discussB.Status != "succeeded" {
		t.Fatalf("discussB failed: %+v", discussB)
	}
	catASessionRefs = append(catASessionRefs, loadAttempts(t, db, discussA.ID)[0].ExecutionSessionRef)
	catBSessionRefs = append(catBSessionRefs, loadAttempts(t, db, discussB.ID)[0].ExecutionSessionRef)

	if catASessionRefs[0] != catASessionRefs[1] {
		t.Fatalf("CatA did not keep one continuous ExecutionSession: %v", catASessionRefs)
	}
	if catBSessionRefs[0] != catBSessionRefs[1] {
		t.Fatalf("CatB did not keep one continuous ExecutionSession: %v", catBSessionRefs)
	}
	joinedA := strings.Join(postUnsealSeenByA, "\n")
	if !strings.Contains(joinedA, "SECRET_BLIND_FINDING_B_REPAIRED") || !strings.Contains(joinedA, "SECRET_BLIND_FINDING_C_ONLY") {
		t.Fatalf("CatA post-unseal delta missing unsealed teammates: %v", postUnsealSeenByA)
	}
	joinedB := strings.Join(postUnsealSeenByB, "\n")
	if !strings.Contains(joinedB, "SECRET_BLIND_FINDING_A_ONLY") || !strings.Contains(joinedB, "SECRET_BLIND_FINDING_C_ONLY") {
		t.Fatalf("CatB post-unseal delta missing unsealed teammates: %v", postUnsealSeenByB)
	}
}

func TestBlindHandoffDelegateIsolatesSiblingsAndUnsealsForContinuation(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ws := domws.Workspace{ID: domid.NewID(), Name: "blind-delegate", Revision: 1}
	coord := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "协调者", Handle: "coord", Executor: "claude", Model: "default", Revision: 1}
	catA := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "猫猫A", Handle: "cata", Executor: "claude", Model: "default", Revision: 1}
	catB := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "猫猫B", Handle: "catb", Executor: "claude", Model: "default", Revision: 1}
	th := domconv.Thread{
		ID:            domid.NewID(),
		WorkspaceID:   ws.ID,
		Title:         "盲研委派测试",
		AgentIDs:      []string{coord.ID, catA.ID, catB.ID},
		CoordinatorID: coord.ID,
		Revision:      1,
		UpdatedAt:     domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		for _, fn := range []func() error{
			func() error { return tx.SaveWorkspace(ws) },
			func() error { return tx.SaveAgent(coord) },
			func() error { return tx.SaveAgent(catA) },
			func() error { return tx.SaveAgent(catB) },
			func() error { return tx.SaveThread(th) },
		} {
			if err := fn(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	catADone := make(chan struct{})
	var catADoneOnce sync.Once
	var catAMsgID, catAStepID string
	coordTurn := 0
	var continuationPrompt string

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		switch {
		case strings.Contains(req.System, "(@coord)"):
			mu.Lock()
			coordTurn++
			turn := coordTurn
			mu.Unlock()
			if turn == 1 {
				for idx, target := range []domws.Agent{catA, catB} {
					payload, _ := json.Marshal(map[string]any{
						"request_id":      fmt.Sprintf("req-%d", idx+1),
						"target_agent_id": target.ID,
						"role":            "researcher",
						"mode":            "delegate",
						"task":            "独立调研方案 " + target.Handle,
					})
					if _, err := execute(ctx, "handoff_task", payload); err != nil {
						return err
					}
				}
				return observe("text", map[string]any{"text": "已并行委派两位成员盲研"})
			}
			mu.Lock()
			continuationPrompt = req.Messages[0].Content[0].Text
			mu.Unlock()
			return observe("text", map[string]any{"text": "已汇总两位盲研结论"})

		case strings.Contains(req.System, "(@cata)"):
			return observe("text", map[string]any{"text": "DELEGATE_BLIND_SECRET_A"})

		case strings.Contains(req.System, "(@catb)"):
			<-catADone
			mu.Lock()
			msgAID, stepAID := catAMsgID, catAStepID
			mu.Unlock()
			body := req.Messages[0].Content[0].Text
			if strings.Contains(body, "DELEGATE_BLIND_SECRET_A") || (stepAID != "" && strings.Contains(body, stepAID)) {
				return fmt.Errorf("catB saw sibling CatA in delegate blind wave: %s", body)
			}
			if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+msgAID+`"}`)); err == nil {
				return errors.New("catB read_context accessed sibling CatA delegated blind message")
			}
			if _, err := execute(ctx, "get_task", json.RawMessage(`{"task_id":"`+stepAID+`"}`)); err == nil {
				return errors.New("catB get_task accessed sibling CatA delegated blind step")
			}
			return observe("text", map[string]any{"text": "DELEGATE_BLIND_SECRET_B"})
		}
		return nil
	})

	adm := admission.New(db, nil, nil, defaultSkillRegistry())
	e := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Skills: defaultSkillRegistry()}
	cancel, wait := startEngine(t, &e)
	defer wait()
	defer cancel()

	run, err := adm.SubmitThreadRun(t.Context(), th.ID, domid.NewID(), domexec.RunInput{
		Message: "请协调者派两个研究员独立盲研",
		Targets: []string{coord.ID},
	}, admission.SubmitOptions{ModelAvailable: true})
	if err != nil {
		t.Fatal(err)
	}

	for {
		var ready bool
		_ = db.Read(t.Context(), func(tx *store.Tx) error {
			steps, _ := tx.Steps(run.ID)
			for _, s := range steps {
				if s.AgentID == catA.ID && s.Status == "succeeded" {
					msgs, _ := tx.Messages(th.ID)
					for _, m := range msgs {
						if m.StepID == s.ID && m.Status == "completed" {
							mu.Lock()
							catAStepID = s.ID
							catAMsgID = m.ID
							mu.Unlock()
							ready = true
						}
					}
				}
			}
			return nil
		})
		if ready {
			catADoneOnce.Do(func() { close(catADone) })
			break
		}
	}

	settled := awaitRun(t, db, run.ID)
	if settled.Status != "succeeded" {
		t.Fatalf("delegate blind run failed: %+v", settled)
	}
	if !strings.Contains(continuationPrompt, "DELEGATE_BLIND_SECRET_A") || !strings.Contains(continuationPrompt, "DELEGATE_BLIND_SECRET_B") {
		t.Fatalf("coordinator continuation did not receive both blind conclusions: %s", continuationPrompt)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		events, err := tx.Events(run.ID, 0)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(events, func(ev domconv.Event) bool { return ev.Type == "blind_batch_unsealed" }) {
			t.Fatalf("missing blind_batch_unsealed event after wave 2: %+v", events)
		}
		msgA, err := tx.MessageMeta(catAMsgID)
		if err != nil {
			return err
		}
		if !msgA.AudienceMeta().IsUnsealed() {
			t.Fatalf("delegated blind message was not unsealed: %+v", msgA)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBlindSealedStepCannotEscapeAndPartialDelegationSkipsContinuation(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ws := domws.Workspace{ID: "ws-blind-guard", Name: "Blind Guard", Revision: 1}
	coord := domws.Agent{ID: "ag-guard-coord", WorkspaceID: ws.ID, DisplayName: "Coord", Handle: "coord", Executor: "claude", Model: "default", Revision: 1}
	catA := domws.Agent{ID: "ag-guard-a", WorkspaceID: ws.ID, DisplayName: "CatA", Handle: "cata", Executor: "claude", Model: "default", Revision: 1}
	catB := domws.Agent{ID: "ag-guard-b", WorkspaceID: ws.ID, DisplayName: "CatB", Handle: "catb", Executor: "claude", Model: "default", Revision: 1}
	th := domconv.Thread{
		ID:            "th-blind-guard",
		WorkspaceID:   ws.ID,
		Title:         "Blind Guard",
		AgentIDs:      []string{coord.ID, catA.ID, catB.ID},
		CoordinatorID: coord.ID,
		UpdatedAt:     domid.Now(),
		Revision:      1,
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		for _, ag := range []domws.Agent{coord, catA, catB} {
			if err := tx.SaveAgent(ag); err != nil {
				return err
			}
			if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: ag.ID, Enabled: true, Revision: 1}); err != nil {
				return err
			}
		}
		return tx.SaveThread(th)
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	coordTurns := 0
	escapeBlocked := false
	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		sys := req.System
		switch {
		case strings.Contains(sys, "Coord"):
			mu.Lock()
			coordTurns++
			turn := coordTurns
			mu.Unlock()
			if turn > 1 {
				return errors.New("public continuation must not run while blind batch has a failed sibling")
			}
			for idx, target := range []domws.Agent{catA, catB} {
				payload, _ := json.Marshal(map[string]any{
					"request_id":      fmt.Sprintf("guard-req-%d", idx+1),
					"target_agent_id": target.ID,
					"role":            "researcher",
					"mode":            "delegate",
					"task":            "独立盲研任务",
				})
				if _, err := execute(ctx, "handoff_task", payload); err != nil {
					return err
				}
			}
			return observe("text", map[string]any{"text": "协调者已派发盲研"})
		case strings.Contains(sys, "CatA"):
			// Sealed blind participant MUST be blocked from escaping via private or blind handoff_task.
			privEscape, _ := json.Marshal(map[string]any{
				"request_id":      "escape-priv",
				"target_agent_id": catB.ID,
				"role":            "responder",
				"mode":            "delegate",
				"audience":        "private",
				"visible_to":      []string{catA.ID, catB.ID},
				"task":            "尝试把盲研结论私发给队友",
			})
			if _, err := execute(ctx, "handoff_task", privEscape); err == nil {
				return errors.New("sealed blind step escaped isolation via private handoff_task")
			}
			blindEscape, _ := json.Marshal(map[string]any{
				"request_id":      "escape-blind",
				"target_agent_id": catB.ID,
				"role":            "responder",
				"mode":            "delegate",
				"audience":        "blind",
				"task":            "尝试把盲研结论推给同批队友",
			})
			if _, err := execute(ctx, "handoff_task", blindEscape); err == nil {
				return errors.New("sealed blind step pushed findings via blind handoff_task")
			}
			mu.Lock()
			escapeBlocked = true
			mu.Unlock()
			return observe("text", map[string]any{"text": "PARTIAL_BLIND_SECRET_A"})
		case strings.Contains(sys, "CatB"):
			return errors.New("simulated CatB failure")
		}
		return nil
	})

	adm := admission.New(db, nil, nil, defaultSkillRegistry())
	e := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Skills: defaultSkillRegistry()}
	cancel, wait := startEngine(t, &e)
	defer wait()
	defer cancel()

	run, err := adm.SubmitThreadRun(t.Context(), th.ID, domid.NewID(), domexec.RunInput{
		Message: "请协调者派发盲研并测试部分失败保护",
		Targets: []string{coord.ID},
	}, admission.SubmitOptions{ModelAvailable: true})
	if err != nil {
		t.Fatal(err)
	}
	settled := awaitRun(t, db, run.ID)
	if settled.Status != "failed" {
		t.Fatalf("expected failed run on CatB failure, got %+v", settled)
	}
	if !escapeBlocked {
		t.Fatal("CatA blind escape guard check did not run")
	}
	if coordTurns != 1 {
		t.Fatalf("coordinator continuation ran prematurely %d times while blind batch was sealed", coordTurns)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		foundSkippedCont := false
		for _, s := range steps {
			if s.Kind == "continuation" {
				if s.Status != "skipped" {
					t.Fatalf("continuation step should be skipped while blind batch is sealed, got %+v", s)
				}
				foundSkippedCont = true
			}
			if s.Audience == domconv.AudienceBlind && s.UnsealedAt != "" {
				t.Fatalf("blind step should remain sealed after partial failure: %+v", s)
			}
		}
		if !foundSkippedCont {
			t.Fatal("expected skipped continuation step")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
