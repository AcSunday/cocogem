package bridge

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type observedEvents struct {
	mu     sync.Mutex
	events []string
	states []string
}

func (o *observedEvents) observe(kind string, data map[string]any) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, kind)
	if kind == "liveness_warning" {
		state, _ := data["state"].(string)
		o.states = append(o.states, state)
	}
	return nil
}

func (o *observedEvents) snapshot() ([]string, []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string{}, o.events...), append([]string{}, o.states...)
}

func TestLivenessFirstResponseTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &observedEvents{}
	live := newLiveness(ctx, cancel, observed.observe, 40*time.Millisecond, time.Second, "warn")
	live.dispatched()
	live.start()
	defer live.stop()
	deadline := time.Now().Add(time.Second)
	for live.failure() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if live.failure() == nil || !strings.Contains(live.failure().Error(), "first_response_timeout") {
		t.Fatalf("first-response timeout missing: %v", live.failure())
	}
}

func TestLivenessStallWarnsWithoutKilling(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &observedEvents{}
	live := newLiveness(ctx, cancel, observed.observe, time.Second, 40*time.Millisecond, "warn")
	live.firstResponse()
	live.dispatched()
	live.start()
	defer live.stop()
	deadline := time.Now().Add(time.Second)
	for len(observed.snapshotStates()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if live.failure() != nil {
		t.Fatalf("warn mode stopped the step: %v", live.failure())
	}
	_, states := observed.snapshot()
	if len(states) == 0 || states[0] != "stalled" {
		t.Fatalf("stall warning missing: %v", states)
	}
}

func TestLivenessToolActivityIsProgress(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &observedEvents{}
	live := newLiveness(ctx, cancel, observed.observe, time.Second, 40*time.Millisecond, "warn")
	live.firstResponse()
	live.toolStarted()
	live.dispatched()
	live.start()
	defer live.stop()
	time.Sleep(120 * time.Millisecond)
	if live.failure() != nil {
		t.Fatalf("tool wait was treated as a stall: %v", live.failure())
	}
	_, states := observed.snapshot()
	foundNotice := false
	for _, state := range states {
		if state == "waiting_tool" {
			foundNotice = true
		}
		if state == "stalled" {
			t.Fatalf("tool activity produced a stall warning: %v", states)
		}
	}
	if !foundNotice {
		t.Fatalf("tool wait was not distinguished: %v", states)
	}
	live.toolFinished()
}

func TestLivenessStallStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &observedEvents{}
	live := newLiveness(ctx, cancel, observed.observe, time.Second, 40*time.Millisecond, "stop")
	live.firstResponse()
	live.dispatched()
	live.start()
	defer live.stop()
	deadline := time.Now().Add(time.Second)
	for live.failure() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if live.failure() == nil || !strings.Contains(live.failure().Error(), "stall_timeout") {
		t.Fatalf("stall stop missing: %v", live.failure())
	}
}

func TestLivenessZeroDisablesChecks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &observedEvents{}
	live := newLiveness(ctx, cancel, observed.observe, 0, 0, "stop")
	live.dispatched()
	live.start()
	time.Sleep(60 * time.Millisecond)
	live.stop()
	if live.failure() != nil {
		t.Fatalf("disabled liveness stopped the step: %v", live.failure())
	}
	if events, _ := observed.snapshot(); len(events) != 0 {
		t.Fatalf("disabled liveness emitted warnings: %v", events)
	}
}

func TestLivenessStallStillRunsWithFirstResponseDisabled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &observedEvents{}
	live := newLiveness(ctx, cancel, observed.observe, 0, 40*time.Millisecond, "warn")
	live.dispatched()
	live.start()
	defer live.stop()
	deadline := time.Now().Add(time.Second)
	for len(observed.snapshotStates()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if states := observed.snapshotStates(); len(states) == 0 || states[0] != "stalled" {
		t.Fatalf("stall warning missing: %v", states)
	}
}

func (o *observedEvents) snapshotStates() []string {
	_, states := o.snapshot()
	return states
}

func TestRunTestHasBoundedLongHostDeadline(t *testing.T) {
	if toolDeadline("read_file") != hostToolDeadline {
		t.Fatal("ordinary host tool deadline changed")
	}
	if toolDeadline("run_test") <= hostToolDeadline || toolDeadline("run_test") > 10*time.Minute {
		t.Fatalf("run_test deadline = %s", toolDeadline("run_test"))
	}
}

func TestLivenessNativeToolReportsActiveToolAndDoesNotExtendStall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var warnings []map[string]any
	live := newLiveness(ctx, cancel, func(kind string, data map[string]any) error {
		if kind == "liveness_warning" {
			warnings = append(warnings, data)
		}
		return nil
	}, time.Minute, 60*time.Second, "warn")

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	live.now = func() time.Time { return now }
	live.dispatched()
	live.firstResponse()
	live.nativeToolStarted("agy:call-1", "run_command")
	live.nativeToolStarted("agy:call-2", "read_file")
	live.nativeToolFinished("agy:call-2") // call-1 must stay active

	now = now.Add(35 * time.Second)
	live.check()
	if len(warnings) != 1 || warnings[0]["state"] != "waiting_tool" || warnings[0]["tool_active"] != true || warnings[0]["active_tool"] != "run_command" {
		t.Fatalf("waiting_tool warning = %+v", warnings)
	}

	// Native tools must not stretch stall beyond 60s, and stalled must preserve tool_active.
	now = now.Add(30 * time.Second)
	live.check()
	if len(warnings) != 2 {
		t.Fatalf("expected stalled warning at 65s, got %+v", warnings)
	}
	stalled := warnings[1]
	if stalled["state"] != "stalled" || stalled["tool_active"] != true || stalled["active_tool"] != "run_command" {
		t.Fatalf("stalled warning = %+v", stalled)
	}
	if stalled["last_progress_at"] == "" {
		t.Fatalf("expected last_progress_at on stalled warning: %+v", stalled)
	}

	// Completing the remaining active tool clears native active tool state.
	live.nativeToolFinished("agy:call-1")
	now = now.Add(65 * time.Second)
	live.check()
	if len(warnings) != 3 || warnings[2]["tool_active"] != false {
		t.Fatalf("expected tool_active=false after native tool finished, got %+v", warnings)
	}
}

func TestLivenessPermissionWaitPausesStallCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var warnings []map[string]any
	live := newLiveness(ctx, cancel, func(kind string, data map[string]any) error {
		if kind == "liveness_warning" {
			warnings = append(warnings, data)
		}
		return nil
	}, time.Minute, 30*time.Second, "stop")

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	live.now = func() time.Time { return now }
	live.dispatched()
	live.firstResponse()
	live.permissionWaitStarted()

	now = now.Add(5 * time.Minute)
	if !live.check() || live.failure() != nil || len(warnings) != 0 {
		t.Fatalf("stall fired while waiting on human permission: err=%v warnings=%+v", live.failure(), warnings)
	}

	live.permissionWaitEnded()
	now = now.Add(10 * time.Second)
	if !live.check() || live.failure() != nil {
		t.Fatalf("stall fired immediately after permission wait ended: err=%v", live.failure())
	}

	now = now.Add(25 * time.Second)
	if live.check() || live.failure() == nil {
		t.Fatal("expected stall timeout after permission wait ended and full stall elapsed")
	}
}
