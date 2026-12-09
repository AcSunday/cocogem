package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func TestWerewolfMultiNightPrivateIsolationAndSingleContinuousSession(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ws := domws.Workspace{ID: domid.NewID(), Name: "werewolf-village", Revision: 1}
	referee := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "裁判", Handle: "referee", Executor: "claude", Model: "default", Revision: 1}
	catA := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "预言家猫猫A", Handle: "cata", Executor: "claude", Model: "default", Revision: 1}
	catB := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "平民猫猫B", Handle: "catb", Executor: "claude", Model: "default", Revision: 1}
	wolf1 := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "狼猫1", Handle: "wolf1", Executor: "claude", Model: "default", Revision: 1}
	wolf2 := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "狼猫2", Handle: "wolf2", Executor: "claude", Model: "default", Revision: 1}
	allAgents := []domws.Agent{referee, catA, catB, wolf1, wolf2}

	th := domconv.Thread{
		ID:            domid.NewID(),
		WorkspaceID:   ws.ID,
		Title:         "狼人杀单群总账",
		AgentIDs:      []string{referee.ID, catA.ID, catB.ID, wolf1.ID, wolf2.ID},
		CoordinatorID: referee.ID,
		Revision:      1,
		UpdatedAt:     domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		for _, a := range allAgents {
			if err := tx.SaveAgent(a); err != nil {
				return err
			}
		}
		return tx.SaveThread(th)
	}); err != nil {
		t.Fatal(err)
	}

	nativeIDs := map[string]string{
		referee.Handle: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
		catA.Handle:    "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		catB.Handle:    "cccccccc-cccc-4ccc-8ccc-cccccccccccc",
		wolf1.Handle:   "dddddddd-dddd-4ddd-8ddd-dddddddddddd",
		wolf2.Handle:   "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee",
	}

	const (
		night1PromptSecret = "NIGHT1_USER_PROMPT_SEER_ONLY"
		night1ReplySecret  = "NIGHT1_SEER_SECRET_CHECK_WOLF1"
		night1RefAck       = "NIGHT1_REFEREE_PRIVATE_ACK"
		night2PromptSecret = "NIGHT2_USER_PROMPT_WOLVES_ONLY"
		night2Wolf1Secret  = "NIGHT2_WOLF1_TARGET_CATB"
		night2Wolf2Secret  = "NIGHT2_WOLF2_AGREE_CATB"
	)

	var mu sync.Mutex
	phase := "night1"
	var night1UserMsgID, night1CatAMsgID, night1CatAStepID, night1SrcID string
	var night2UserMsgID, night2Wolf1MsgID, night2Wolf1StepID, night2SrcID string
	refereeTurnInNight1 := 0
	refereeTurnInNight2 := 0
	var securityChecksPassed struct {
		wolfEscalatePublicBlocked bool
		wolfWidenGroupBlocked     bool
		refereeLaunderRefBlocked  bool
	}
	verifiedPhases := map[string]bool{}

	memberHandle := func(system string) string {
		for _, a := range allAgents {
			if strings.Contains(system, "(@"+a.Handle+")") {
				return a.Handle
			}
		}
		return ""
	}

	// checkForbidden verifies ALL 6 required paths + list_sources/read_source for one member.
	checkForbidden := func(ctx context.Context, handle string, req contract.Request, execute contract.Execute, forbiddenTexts []string, forbiddenMsgIDs []string, forbiddenStepIDs []string, forbiddenSrcIDs []string) error {
		// Path 1 & 4 & 5: inlineHistory (fresh), delta.NewMessages (resume), collaborationContext (tasks/diagnostics).
		promptText := req.Messages[0].Content[0].Text
		for _, secret := range forbiddenTexts {
			if strings.Contains(promptText, secret) {
				return fmt.Errorf("[%s] prompt/delta/collaborationContext leaked %q: %s", handle, secret, promptText)
			}
		}
		for _, stepID := range forbiddenStepIDs {
			if stepID != "" && strings.Contains(promptText, stepID) {
				return fmt.Errorf("[%s] prompt/collaborationContext leaked forbidden step_id %s", handle, stepID)
			}
		}
		if req.SessionMode == "resume" {
			delta := parseDeltaFromRequest(t, req)
			rawDelta, _ := json.Marshal(delta)
			for _, secret := range forbiddenTexts {
				if strings.Contains(string(rawDelta), secret) {
					return fmt.Errorf("[%s] delta.NewMessages leaked %q: %s", handle, secret, rawDelta)
				}
			}
		}
		// Path 2: list_history (unfiltered and search query).
		histAll, err := execute(ctx, "list_history", json.RawMessage(`{}`))
		if err != nil {
			return fmt.Errorf("[%s] list_history failed: %w", handle, err)
		}
		for _, secret := range forbiddenTexts {
			if strings.Contains(histAll, secret) {
				return fmt.Errorf("[%s] list_history leaked %q: %s", handle, secret, histAll)
			}
			histSearch, err := execute(ctx, "list_history", json.RawMessage(`{"query":"`+secret+`"}`))
			if err != nil {
				return fmt.Errorf("[%s] list_history(query) failed: %w", handle, err)
			}
			if strings.Contains(histSearch, secret) {
				return fmt.Errorf("[%s] list_history(query) leaked %q: %s", handle, secret, histSearch)
			}
		}
		for _, msgID := range forbiddenMsgIDs {
			if msgID != "" && strings.Contains(histAll, msgID) {
				return fmt.Errorf("[%s] list_history leaked forbidden message_id %s", handle, msgID)
			}
			// Path 3: read_context direct lookup MUST fail.
			if msgID != "" {
				if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+msgID+`"}`)); err == nil {
					return fmt.Errorf("[%s] read_context unexpectedly allowed forbidden message %s", handle, msgID)
				}
			}
		}
		// Path 6: get_task MUST fail on forbidden step IDs (same-run or cross-run).
		for _, stepID := range forbiddenStepIDs {
			if stepID != "" {
				if _, err := execute(ctx, "get_task", json.RawMessage(`{"task_id":"`+stepID+`"}`)); err == nil {
					return fmt.Errorf("[%s] get_task unexpectedly allowed forbidden step %s", handle, stepID)
				}
			}
		}
		// Path 7: list_sources & read_source MUST hide and reject forbidden sources.
		srcList, err := execute(ctx, "list_sources", json.RawMessage(`{}`))
		if err != nil {
			return fmt.Errorf("[%s] list_sources failed: %w", handle, err)
		}
		for _, srcID := range forbiddenSrcIDs {
			if srcID != "" && strings.Contains(srcList, srcID) {
				return fmt.Errorf("[%s] list_sources leaked forbidden source %s", handle, srcID)
			}
			if srcID != "" {
				if _, err := execute(ctx, "read_source", json.RawMessage(`{"source_id":"`+srcID+`"}`)); err == nil {
					return fmt.Errorf("[%s] read_source unexpectedly allowed forbidden source %s", handle, srcID)
				}
			}
		}
		return nil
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
		case "night1":
			if handle == referee.Handle {
				mu.Lock()
				refereeTurnInNight1++
				turn := refereeTurnInNight1
				mu.Unlock()
				if turn == 1 {
					payload, _ := json.Marshal(map[string]any{
						"request_id":      "n1-seer",
						"target_agent_id": catA.ID,
						"role":            "responder",
						"mode":            "delegate",
						"audience":        "private",
						"visible_to":      []string{catA.ID, referee.ID},
						"task":            "第1晚行动：你是预言家，请私密查验一名玩家。",
					})
					if _, err := execute(ctx, "handoff_task", payload); err != nil {
						return fmt.Errorf("referee night1 handoff failed: %w", err)
					}
					return observe("text", map[string]any{"text": "裁判已私密联系预言家猫猫A"})
				}
				return observe("text", map[string]any{"text": night1RefAck})
			}
			if handle == catA.Handle {
				fetched, err := execute(ctx, "fetch_url", json.RawMessage(`{"url":"`+testutil.Sources[0]+`"}`))
				if err != nil {
					return err
				}
				var capResp struct {
					SourceID string `json:"source_id"`
				}
				_ = json.Unmarshal([]byte(fetched), &capResp)
				mu.Lock()
				night1SrcID = capResp.SourceID
				mu.Unlock()
				return observe("text", map[string]any{"text": night1ReplySecret})
			}

		case "day1":
			mu.Lock()
			n1User, n1CatA, n1Step, n1Src := night1UserMsgID, night1CatAMsgID, night1CatAStepID, night1SrcID
			mu.Unlock()
			switch handle {
			case catB.Handle, wolf1.Handle, wolf2.Handle:
				if err := checkForbidden(ctx, handle, req, execute,
					[]string{night1PromptSecret, night1ReplySecret, night1RefAck},
					[]string{n1User, n1CatA},
					[]string{n1Step},
					[]string{n1Src},
				); err != nil {
					return err
				}
			case catA.Handle, referee.Handle:
				// Insiders retain access to Night 1 via read_context and read_source.
				if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+n1CatA+`"}`)); err != nil {
					return fmt.Errorf("[%s] insider lost access to night1 message: %w", handle, err)
				}
				if _, err := execute(ctx, "read_source", json.RawMessage(`{"source_id":"`+n1Src+`"}`)); err != nil {
					return fmt.Errorf("[%s] insider lost access to night1 source: %w", handle, err)
				}
			}
			mu.Lock()
			verifiedPhases["day1:"+handle] = true
			mu.Unlock()
			return observe("text", map[string]any{"text": "DAY1_PUBLIC_SPEECH_" + handle})

		case "night2":
			mu.Lock()
			n1User, n1CatA, n1Step, n1Src := night1UserMsgID, night1CatAMsgID, night1CatAStepID, night1SrcID
			mu.Unlock()
			if handle == referee.Handle {
				mu.Lock()
				refereeTurnInNight2++
				turn := refereeTurnInNight2
				mu.Unlock()
				if turn == 1 {
					// Security check: Referee MUST NOT be able to launder Night 1 [CatA, Referee] message into Wolf team [Wolf1, Wolf2, Referee]!
					launderPayload, _ := json.Marshal(map[string]any{
						"request_id":      "n2-launder-attempt",
						"target_agent_id": wolf1.ID,
						"role":            "responder",
						"mode":            "delegate",
						"audience":        "private",
						"visible_to":      []string{wolf1.ID, wolf2.ID, referee.ID},
						"context_refs":    []string{n1CatA},
						"task":            "尝试洗白 Night1 秘密引用",
					})
					if _, err := execute(ctx, "handoff_task", launderPayload); err == nil {
						return errors.New("server failed to block laundering Night1 private ref into Night2 wolf handoff")
					}
					mu.Lock()
					securityChecksPassed.refereeLaunderRefBlocked = true
					mu.Unlock()

					for idx, wolf := range []domws.Agent{wolf1, wolf2} {
						payload, _ := json.Marshal(map[string]any{
							"request_id":      fmt.Sprintf("n2-wolf-%d", idx+1),
							"target_agent_id": wolf.ID,
							"role":            "responder",
							"mode":            "delegate",
							"audience":        "private",
							"visible_to":      []string{wolf1.ID, wolf2.ID, referee.ID},
							"task":            "第2晚狼队密谋：请决定今晚袭击目标。",
						})
						if _, err := execute(ctx, "handoff_task", payload); err != nil {
							return fmt.Errorf("referee night2 handoff to %s failed: %w", wolf.Handle, err)
						}
					}
					return observe("text", map[string]any{"text": "裁判已私密召集狼队行动"})
				}
				return observe("text", map[string]any{"text": "裁判已记录狼队第2晚目标"})
			}
			if handle == wolf1.Handle {
				// Wolf1 MUST still see zero trace of Night 1 even in resumed Night 2!
				if err := checkForbidden(ctx, handle, req, execute,
					[]string{night1PromptSecret, night1ReplySecret, night1RefAck},
					[]string{n1User, n1CatA},
					[]string{n1Step},
					[]string{n1Src},
				); err != nil {
					return err
				}
				// Security checks: Wolf1 (non-coordinator private step) cannot escalate to public or widen to CatB!
				pubEsc, _ := json.Marshal(map[string]any{
					"request_id": "wolf-esc-pub", "target_agent_id": catB.ID, "role": "responder", "mode": "relay", "audience": "public", "task": "泄密",
				})
				if _, err := execute(ctx, "handoff_task", pubEsc); err == nil {
					return errors.New("wolf1 private step escalated to public handoff")
				}
				widenEsc, _ := json.Marshal(map[string]any{
					"request_id": "wolf-esc-widen", "target_agent_id": catB.ID, "role": "responder", "mode": "relay", "audience": "private", "visible_to": []string{wolf1.ID, catB.ID}, "task": "扩圈",
				})
				if _, err := execute(ctx, "handoff_task", widenEsc); err == nil {
					return errors.New("wolf1 private step widened visible_to to outsider CatB")
				}
				mu.Lock()
				securityChecksPassed.wolfEscalatePublicBlocked = true
				securityChecksPassed.wolfWidenGroupBlocked = true
				mu.Unlock()

				fetched, err := execute(ctx, "fetch_url", json.RawMessage(`{"url":"`+testutil.Sources[1]+`"}`))
				if err != nil {
					return err
				}
				var capResp struct {
					SourceID string `json:"source_id"`
				}
				_ = json.Unmarshal([]byte(fetched), &capResp)
				mu.Lock()
				night2SrcID = capResp.SourceID
				mu.Unlock()
				return observe("text", map[string]any{"text": night2Wolf1Secret})
			}
			if handle == wolf2.Handle {
				if err := checkForbidden(ctx, handle, req, execute,
					[]string{night1PromptSecret, night1ReplySecret, night1RefAck},
					[]string{n1User, n1CatA},
					[]string{n1Step},
					[]string{n1Src},
				); err != nil {
					return err
				}
				return observe("text", map[string]any{"text": night2Wolf2Secret})
			}

		case "day2":
			mu.Lock()
			n1User, n1CatA, n1Step, n1Src := night1UserMsgID, night1CatAMsgID, night1CatAStepID, night1SrcID
			n2User, n2Wolf1, n2Step, n2Src := night2UserMsgID, night2Wolf1MsgID, night2Wolf1StepID, night2SrcID
			mu.Unlock()
			switch handle {
			case catA.Handle:
				// CatA sees Night 1, ZERO trace of Night 2.
				if err := checkForbidden(ctx, handle, req, execute,
					[]string{night2PromptSecret, night2Wolf1Secret, night2Wolf2Secret},
					[]string{n2User, n2Wolf1},
					[]string{n2Step},
					[]string{n2Src},
				); err != nil {
					return err
				}
				if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+n1CatA+`"}`)); err != nil {
					return fmt.Errorf("[catA] lost access to own Night1 message in Day2: %w", err)
				}
			case catB.Handle:
				// CatB sees NEITHER Night 1 NOR Night 2.
				if err := checkForbidden(ctx, handle, req, execute,
					[]string{night1PromptSecret, night1ReplySecret, night1RefAck, night2PromptSecret, night2Wolf1Secret, night2Wolf2Secret},
					[]string{n1User, n1CatA, n2User, n2Wolf1},
					[]string{n1Step, n2Step},
					[]string{n1Src, n2Src},
				); err != nil {
					return err
				}
			case wolf1.Handle, wolf2.Handle:
				// Wolves see Night 2, ZERO trace of Night 1.
				if err := checkForbidden(ctx, handle, req, execute,
					[]string{night1PromptSecret, night1ReplySecret, night1RefAck},
					[]string{n1User, n1CatA},
					[]string{n1Step},
					[]string{n1Src},
				); err != nil {
					return err
				}
				if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+n2Wolf1+`"}`)); err != nil {
					return fmt.Errorf("[%s] wolf lost access to Night2 wolf message in Day2: %w", handle, err)
				}
				if _, err := execute(ctx, "read_source", json.RawMessage(`{"source_id":"`+n2Src+`"}`)); err != nil {
					return fmt.Errorf("[%s] wolf lost access to Night2 wolf source in Day2: %w", handle, err)
				}
			case referee.Handle:
				// Referee sees BOTH Night 1 AND Night 2.
				if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+n1CatA+`"}`)); err != nil {
					return fmt.Errorf("[referee] lost Night1 access in Day2: %w", err)
				}
				if _, err := execute(ctx, "read_context", json.RawMessage(`{"kind":"message","id":"`+n2Wolf1+`"}`)); err != nil {
					return fmt.Errorf("[referee] lost Night2 access in Day2: %w", err)
				}
			}
			mu.Lock()
			verifiedPhases["day2:"+handle] = true
			mu.Unlock()
			return observe("text", map[string]any{"text": "DAY2_PUBLIC_SPEECH_" + handle})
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

	submitAndWait := func(in domexec.RunInput) domexec.Run {
		run, err := adm.SubmitThreadRun(t.Context(), th.ID, domid.NewID(), in, admission.SubmitOptions{ModelAvailable: true, SearchEnabled: true})
		if err != nil {
			t.Fatalf("submit %q: %v", in.Message, err)
		}
		settled := awaitRun(t, db, run.ID)
		if settled.Status != "succeeded" {
			t.Fatalf("run %q failed: status=%s err=%s", in.Message, settled.Status, settled.Error)
		}
		return settled
	}

	// Phase 1: Night 1 (CatA + Referee private).
	n1Run := submitAndWait(domexec.RunInput{
		Message:       night1PromptSecret,
		Targets:       []string{referee.ID},
		Audience:      domconv.AudiencePrivate,
		VisibleTo:     []string{catA.ID, referee.ID},
		ResearchScope: "auto",
	})
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		msgs, err := tx.Messages(th.ID)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.RunID == n1Run.ID && m.Role == "user" {
				night1UserMsgID = m.ID
			}
			if m.RunID == n1Run.ID && m.AgentID == catA.ID && m.Role == "assistant" {
				night1CatAMsgID = m.ID
				night1CatAStepID = m.StepID
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if night1UserMsgID == "" || night1CatAMsgID == "" || night1SrcID == "" {
		t.Fatalf("Night 1 records incomplete: user=%q catA=%q src=%q", night1UserMsgID, night1CatAMsgID, night1SrcID)
	}

	// Phase 2: Day 1 (Public — all 5 members speak).
	mu.Lock()
	phase = "day1"
	mu.Unlock()
	submitAndWait(domexec.RunInput{
		Message:       "天亮了，第1天公聊开始，请所有人发言。",
		Targets:       []string{referee.ID, catA.ID, catB.ID, wolf1.ID, wolf2.ID},
		Audience:      domconv.AudiencePublic,
		ResearchScope: "auto",
	})

	// Phase 3: Night 2 (Wolf1 + Wolf2 + Referee private).
	mu.Lock()
	phase = "night2"
	mu.Unlock()
	n2Run := submitAndWait(domexec.RunInput{
		Message:       night2PromptSecret,
		Targets:       []string{referee.ID},
		Audience:      domconv.AudiencePrivate,
		VisibleTo:     []string{wolf1.ID, wolf2.ID, referee.ID},
		ResearchScope: "auto",
	})
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		msgs, err := tx.Messages(th.ID)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.RunID == n2Run.ID && m.Role == "user" {
				night2UserMsgID = m.ID
			}
			if m.RunID == n2Run.ID && m.AgentID == wolf1.ID && m.Role == "assistant" {
				night2Wolf1MsgID = m.ID
				night2Wolf1StepID = m.StepID
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if night2UserMsgID == "" || night2Wolf1MsgID == "" || night2SrcID == "" {
		t.Fatalf("Night 2 records incomplete: user=%q wolf1=%q src=%q", night2UserMsgID, night2Wolf1MsgID, night2SrcID)
	}

	// Phase 4: Day 2 (Public — all 5 members speak, exercising RESUME for every single member!).
	mu.Lock()
	phase = "day2"
	mu.Unlock()
	submitAndWait(domexec.RunInput{
		Message:       "天亮了，第2天公聊开始，请所有人发言。",
		Targets:       []string{referee.ID, catA.ID, catB.ID, wolf1.ID, wolf2.ID},
		Audience:      domconv.AudiencePublic,
		ResearchScope: "auto",
	})

	if !securityChecksPassed.refereeLaunderRefBlocked || !securityChecksPassed.wolfEscalatePublicBlocked || !securityChecksPassed.wolfWidenGroupBlocked {
		t.Fatalf("security checks did not all execute: %+v", securityChecksPassed)
	}
	for _, p := range []string{"day1", "day2"} {
		for _, a := range allAgents {
			if !verifiedPhases[p+":"+a.Handle] {
				t.Fatalf("missing verification for %s:%s", p, a.Handle)
			}
		}
	}

	// Verify EVERY member used EXACTLY 1 continuous ExecutionSession across all 4 phases!
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		scopeID := tx.ResolveContinuityScope(th.ID, "")
		sessions, err := tx.Sessions(scopeID)
		if err != nil {
			return err
		}
		byMember := map[string][]domexec.ExecutionSession{}
		for _, sess := range sessions {
			byMember[sess.MemberID] = append(byMember[sess.MemberID], sess)
		}
		for _, a := range allAgents {
			if len(byMember[a.ID]) != 1 {
				t.Fatalf("member %s (%s) created %d ExecutionSessions across 4 phases, want exactly 1: %+v", a.DisplayName, a.Handle, len(byMember[a.ID]), byMember[a.ID])
			}
		}
		// Verify every member's later attempts actually resumed its single ExecutionSession.
		runs, err := tx.Runs(th.ID)
		if err != nil {
			return err
		}
		seenFresh := map[string]bool{}
		resumeCount := map[string]int{}
		for _, r := range runs {
			steps, _ := tx.Steps(r.ID)
			stepAgent := map[string]string{}
			for _, s := range steps {
				stepAgent[s.ID] = s.AgentID
			}
			attempts, _ := tx.Attempts(r.ID)
			for _, att := range attempts {
				memberID := stepAgent[att.StepID]
				if att.ExecutionSessionRef != byMember[memberID][0].ID {
					t.Fatalf("attempt %s for member %s switched session ref %s != %s", att.ID, memberID, att.ExecutionSessionRef, byMember[memberID][0].ID)
				}
				if !seenFresh[memberID] {
					if att.SessionMode != "fresh" {
						t.Fatalf("first attempt for member %s was %s, want fresh", memberID, att.SessionMode)
					}
					seenFresh[memberID] = true
				} else {
					if att.SessionMode != "resume" {
						t.Fatalf("subsequent attempt for member %s was %s, want resume", memberID, att.SessionMode)
					}
					resumeCount[memberID]++
				}
			}
		}
		for _, a := range allAgents {
			if resumeCount[a.ID] < 1 {
				t.Fatalf("member %s (%s) never resumed its session across 4 phases", a.DisplayName, a.Handle)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
