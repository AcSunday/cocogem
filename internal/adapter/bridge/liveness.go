package bridge

import (
	"context"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"sync"
	"time"
)

// hostToolDeadline bounds one ordinary host tool call. run_test has its own
// bounded host timeout so a real test run is not cut off after 20 seconds.
const hostToolDeadline = 20 * time.Second

const testToolDeadline = 10 * time.Minute

func toolDeadline(name string) time.Duration {
	if name == "run_test" || name == "run_command" || name == "preview_page" {
		return testToolDeadline
	}
	return hostToolDeadline
}

type activeNativeTool struct {
	name      string
	startedAt time.Time
}

// liveness separates first-response waiting, host tool budgets, active native
// tools, permission waits, and true silence. A parsed zero disables that
// individual check; defaults belong to config.
type liveness struct {
	ctx     context.Context
	cancel  context.CancelFunc
	observe contract.Observe
	first   time.Duration
	stall   time.Duration
	action  string
	started time.Time
	now     func() time.Time

	mu              sync.Mutex
	processLive     bool
	firstSeen       bool
	lastProgress    time.Time
	lastType        string
	hostToolUntil   time.Time
	tools           int
	nativeTools     map[string]activeNativeTool
	permissionWaits int
	warned          map[string]bool
	err             error
	watchStarted    bool
	stopped         bool
	done            chan struct{}
	stopCh          chan struct{}
	stopOnce        sync.Once
}

func newLiveness(ctx context.Context, cancel context.CancelFunc, observe contract.Observe, first, stall time.Duration, action string) *liveness {
	if action != "stop" {
		action = "warn"
	}
	now := time.Now()
	return &liveness{
		ctx: ctx, cancel: cancel, observe: observe, first: first, stall: stall, action: action,
		started: now, lastProgress: now, nativeTools: map[string]activeNativeTool{},
		warned: map[string]bool{}, done: make(chan struct{}), stopCh: make(chan struct{}),
	}
}

func (l *liveness) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

func (l *liveness) start() {
	l.mu.Lock()
	if l.stopped || l.watchStarted {
		l.mu.Unlock()
		return
	}
	l.watchStarted = true
	l.mu.Unlock()
	// Two disabled checks need no timer at all.
	if l.first <= 0 && l.stall <= 0 {
		close(l.done)
		return
	}
	go func() {
		defer close(l.done)
		var interval time.Duration
		for _, limit := range []time.Duration{l.first, l.stall} {
			if limit > 0 && (interval == 0 || limit < interval) {
				interval = limit
			}
		}
		interval /= 4
		if interval < 20*time.Millisecond {
			interval = 20 * time.Millisecond
		}
		if interval > time.Second {
			interval = time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-l.ctx.Done():
				return
			case <-l.stopCh:
				return
			case <-ticker.C:
				if !l.check() {
					return
				}
			}
		}
	}()
}

func (l *liveness) stop() {
	l.mu.Lock()
	wasStarted := l.watchStarted
	l.stopped = true
	l.mu.Unlock()
	l.stopOnce.Do(func() { close(l.stopCh) })
	if wasStarted {
		<-l.done
	}
}

// dispatched starts the first-response clock at the real process launch, not
// while work directories and CLI arguments are still being prepared.
func (l *liveness) dispatched() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	l.processLive = true
	l.started = now
	l.lastProgress = now
	delete(l.warned, "waiting_first_response")
}

// valid records activity only after an adapter has validated the protocol item.
func (l *liveness) valid(kind string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.progressLocked(kind)
}

func (l *liveness) progressLocked(kind string) {
	l.firstSeen = true
	l.lastProgress = l.clock()
	l.lastType = kind
	delete(l.warned, "stalled")
	delete(l.warned, "waiting_tool")
}

// firstResponse is kept for tests and adapters whose valid activity has no
// finer kind. Production parsers call valid with the protocol item type.
func (l *liveness) firstResponse() { l.valid("response") }

// notice records a protocol extension without treating heartbeat noise as progress.
func (l *liveness) notice(eventType string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lastType = eventType
}

func (l *liveness) toolStarted(limit ...time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	lim := hostToolDeadline
	if len(limit) > 0 && limit[0] > 0 {
		lim = limit[0]
	}
	until := now.Add(lim)
	if l.tools == 0 || until.After(l.hostToolUntil) {
		l.hostToolUntil = until
	}
	l.tools++
	l.progressLocked("tool")
}

func (l *liveness) toolFinished() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tools > 0 {
		l.tools--
	}
	if l.tools == 0 {
		l.hostToolUntil = time.Time{}
	}
	l.progressLocked("tool")
}

// nativeToolStarted tracks an in-flight CLI-owned tool by call ID so stall
// warnings report accurate tool_active/active_tool metadata without extending
// the step's stall threshold.
func (l *liveness) nativeToolStarted(callID, name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	safeName := contract.SafeToken(name)
	if callID == "" {
		callID = safeName
	}
	if l.nativeTools == nil {
		l.nativeTools = map[string]activeNativeTool{}
	}
	l.nativeTools[callID] = activeNativeTool{name: safeName, startedAt: l.clock()}
	l.progressLocked("tool")
}

func (l *liveness) nativeToolFinished(callID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if callID != "" {
		delete(l.nativeTools, callID)
	}
	l.progressLocked("tool")
}

// permissionWaitStarted pauses stall evaluation while waiting for a human
// permission decision.
func (l *liveness) permissionWaitStarted() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.permissionWaits++
}

func (l *liveness) permissionWaitEnded() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.permissionWaits > 0 {
		l.permissionWaits--
	}
	if l.permissionWaits == 0 {
		l.progressLocked("permission_wait")
	}
}

func (l *liveness) activeToolNameLocked() string {
	var bestID string
	var best activeNativeTool
	for id, tool := range l.nativeTools {
		if bestID == "" || tool.startedAt.Before(best.startedAt) || (tool.startedAt.Equal(best.startedAt) && id < bestID) {
			bestID = id
			best = tool
		}
	}
	return best.name
}

func (l *liveness) warningPayloadLocked(state string, silence time.Duration, toolActive bool) map[string]any {
	payload := map[string]any{
		"state":            state,
		"silence_seconds":  int(silence.Seconds()),
		"last_event_type":  contract.SafeToken(l.lastType),
		"process_alive":    true,
		"tool_active":      toolActive,
		"last_progress_at": l.lastProgress.UTC().Format(time.RFC3339),
	}
	if activeTool := l.activeToolNameLocked(); activeTool != "" {
		payload["active_tool"] = activeTool
	}
	return payload
}

func (l *liveness) failure() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

func (l *liveness) check() bool {
	l.mu.Lock()
	if !l.processLive {
		l.mu.Unlock()
		return true
	}
	now := l.clock()
	if l.first > 0 && !l.firstSeen {
		elapsed := now.Sub(l.started)
		if elapsed >= l.first {
			l.err = contract.NewFailure(contract.FailureFirstResponseTimeout, "native CLI produced no validated response within %s (last event: %s)", l.first, contract.SafeToken(l.lastType))
			l.mu.Unlock()
			l.cancel()
			return false
		}
		if elapsed >= l.first/2 && !l.warned["waiting_first_response"] {
			l.warned["waiting_first_response"] = true
			last := contract.SafeToken(l.lastType)
			l.mu.Unlock()
			_ = l.observe("liveness_warning", map[string]any{"state": "waiting_first_response", "silence_seconds": int(elapsed.Seconds()), "last_event_type": last, "process_alive": true, "tool_active": false})
			return true
		}
		l.mu.Unlock()
		return true
	}
	if l.stall <= 0 || l.permissionWaits > 0 {
		l.mu.Unlock()
		return true
	}
	// An in-flight host MCP tool gets its own bounded window; after that the
	// watchdog judges silence normally.
	if l.tools > 0 && now.Before(l.hostToolUntil) {
		if now.Sub(l.lastProgress) >= l.stall/2 && !l.warned["waiting_tool"] {
			l.warned["waiting_tool"] = true
			payload := l.warningPayloadLocked("waiting_tool", now.Sub(l.lastProgress), true)
			l.mu.Unlock()
			_ = l.observe("liveness_warning", payload)
			return true
		}
		l.mu.Unlock()
		return true
	}
	silence := now.Sub(l.lastProgress)
	if silence < l.stall {
		// Native tools surface waiting_tool at stall/2 without extending stall.
		if len(l.nativeTools) > 0 && silence >= l.stall/2 && !l.warned["waiting_tool"] {
			l.warned["waiting_tool"] = true
			payload := l.warningPayloadLocked("waiting_tool", silence, true)
			l.mu.Unlock()
			_ = l.observe("liveness_warning", payload)
			return true
		}
		l.mu.Unlock()
		return true
	}
	if l.action == "stop" {
		l.err = contract.NewFailure(contract.FailureStallTimeout, "native CLI made no validated progress for %s (last event: %s)", l.stall, contract.SafeToken(l.lastType))
		l.mu.Unlock()
		l.cancel()
		return false
	}
	if !l.warned["stalled"] {
		l.warned["stalled"] = true
		toolActive := len(l.nativeTools) > 0 || l.tools > 0
		payload := l.warningPayloadLocked("stalled", silence, toolActive)
		l.mu.Unlock()
		_ = l.observe("liveness_warning", payload)
		return true
	}
	l.mu.Unlock()
	return true
}
