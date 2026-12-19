package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
)

type boundedBuffer struct {
	mu       sync.Mutex
	data     bytes.Buffer
	limit    int
	truncate bool
}

type byteCounter int64

func (b *byteCounter) Write(p []byte) (int, error) {
	*b += byteCounter(len(p))
	return len(p), nil
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.data.Len()+len(p) > b.limit {
		if b.truncate {
			_, _ = b.data.Write(p[:max(0, b.limit-b.data.Len())])
			return len(p), nil
		}
		return 0, errors.New("CLI output exceeds budget")
	}
	return b.data.Write(p)
}
func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String()
}

func runProbe(ctx context.Context, cmd *exec.Cmd) error {
	if err := configureProcess(cmd); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	joinCancel := watchCancel(ctx, func() { terminateProcess(cmd) })
	defer joinCancel()
	return cmd.Wait()
}

// watchCancel runs stop when ctx is canceled and returns a join that cannot
// return before that callback finishes, so a late signal cannot outlive the
// call and hit a reused process id.
func watchCancel(ctx context.Context, stop func()) func() {
	done := make(chan struct{})
	after := context.AfterFunc(ctx, func() {
		defer close(done)
		stop()
	})
	var once sync.Once
	return func() {
		once.Do(func() {
			if after() {
				close(done)
				return
			}
			<-done
		})
	}
}

// processGroupGrace bounds the polite phase of the best-effort group stop.
// The verdict always comes from checking the group afterwards, not from it.
const processGroupGrace = 250 * time.Millisecond

// Configurable timings for bounded cancellation, post-terminal drain, and
// escaped-descendant observation. Tests may lower these to keep runs fast.
var (
	cancelStdoutDrainGrace = 500 * time.Millisecond
	postTerminalDrainGrace = 2 * time.Second
	postTerminalExitGrace  = 250 * time.Millisecond
	parseUnblockGrace      = time.Second
	descendantPollInterval = 2 * time.Second
	stopPollingGrace       = 500 * time.Millisecond
	observerPersistGrace   = 500 * time.Millisecond
)

// ProcessTracker records the root process and any verified descendants (such as
// detached PTY shells or session leaders in distinct PGIDs) so termination and
// convergence cover the full process tree without blind group signaling.
type ProcessTracker struct {
	cmd         *exec.Cmd
	gate        *Bridge
	sigMu       sync.Mutex
	waitStarted atomic.Bool
	reaped      atomic.Bool

	mu             sync.Mutex
	root           proc.Identity
	owned          bool
	tracked        map[int]proc.Identity
	live           map[int]proc.Identity
	lastEmittedKey string
	pollStarted    bool
	pollStop       chan struct{}
	pollDone       chan struct{}
	pollStopOnce   sync.Once
}

func newProcessTracker(cmd *exec.Cmd, id proc.Identity, owned bool, gate *Bridge) *ProcessTracker {
	root := id
	if !owned && cmd != nil && cmd.Process != nil {
		root = proc.Identity{PID: cmd.Process.Pid, PGID: cmd.Process.Pid}
	}
	return &ProcessTracker{
		cmd:      cmd,
		gate:     gate,
		root:     root,
		owned:    owned,
		tracked:  map[int]proc.Identity{},
		live:     map[int]proc.Identity{},
		pollStop: make(chan struct{}),
		pollDone: make(chan struct{}),
	}
}

func (t *ProcessTracker) SetIdentity(id proc.Identity, owned bool) {
	t.setIdentity(id, owned)
}

func (t *ProcessTracker) setIdentity(id proc.Identity, owned bool) {
	t.mu.Lock()
	if owned {
		t.root = id
		t.owned = true
	} else if t.cmd != nil && t.cmd.Process != nil {
		t.root = proc.Identity{PID: t.cmd.Process.Pid, PGID: t.cmd.Process.Pid}
		t.owned = false
	}
	t.mu.Unlock()
}

// MarkReaped records that cmd.Wait() has returned for the root process. Once
// reaped, any live process holding root.PID is guaranteed to be PID reuse.
func (t *ProcessTracker) MarkReaped() {
	if t != nil {
		t.reaped.Store(true)
	}
}

func (t *ProcessTracker) treeOptions(root proc.Identity) proc.TreeOptions {
	waitStarted := t.waitStarted.Load()
	reaped := t.reaped.Load()
	return proc.TreeOptions{
		// Once cmd.Wait() has started, an unrecorded root (Start == "") cannot
		// be distinguished from PID reuse between kernel wait4 and cmd.Wait()
		// returning (for example while waiting for a stdin copy goroutine).
		RootReaped:   reaped || (waitStarted && root.Start == ""),
		RootUnreaped: !waitStarted && !reaped,
		IsRootReaped: func() bool {
			return t.reaped.Load() || (t.waitStarted.Load() && root.Start == "")
		},
		IsRootUnreaped: func() bool {
			return !t.waitStarted.Load() && !t.reaped.Load()
		},
	}
}

// StartWait snapshots any live children in root's PGID while root is still
// guaranteed unreaped, then disables the unreaped direct-handle fallback under
// sigMu and starts cmd.Wait() in a goroutine that sets reaped immediately on
// return.
func (t *ProcessTracker) StartWait() <-chan error {
	_ = t.snapshotInMemory()
	t.sigMu.Lock()
	t.waitStarted.Store(true)
	t.sigMu.Unlock()
	done := make(chan error, 1)
	go func() {
		err := t.cmd.Wait()
		t.reaped.Store(true)
		done <- err
	}()
	return done
}

// StartPolling periodically snapshots descendants so escaped-PGID children are
// persisted onto the attempt before a server crash or restart.
func (t *ProcessTracker) StartPolling(interval time.Duration) {
	if interval <= 0 {
		return
	}
	t.mu.Lock()
	if t.pollStarted || !t.owned || t.root.PID <= 0 {
		t.mu.Unlock()
		return
	}
	t.pollStarted = true
	t.mu.Unlock()
	go func() {
		defer close(t.pollDone)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-t.pollStop:
				return
			case <-ticker.C:
				t.Snapshot()
			}
		}
	}()
}

// StopPolling halts the background descendant observer and waits up to
// stopPollingGrace so a blocked persistence callback cannot stall shutdown.
func (t *ProcessTracker) StopPolling() {
	if t == nil {
		return
	}
	t.mu.Lock()
	started := t.pollStarted
	t.mu.Unlock()
	t.pollStopOnce.Do(func() { close(t.pollStop) })
	if !started {
		return
	}
	timer := time.NewTimer(stopPollingGrace)
	defer timer.Stop()
	select {
	case <-t.pollDone:
	case <-timer.C:
	}
}

// snapshotInMemory refreshes verified descendants (walking from both root and
// already-tracked escaped descendants) without performing persistence I/O.
func (t *ProcessTracker) snapshotInMemory() []proc.Identity {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	root := t.root
	existing := make([]proc.Identity, 0, len(t.tracked))
	for _, d := range t.tracked {
		existing = append(existing, d)
	}
	t.mu.Unlock()

	if root.PID > 0 || len(existing) > 0 {
		opts := t.treeOptions(root)
		hadUnreaped := opts.RootUnreaped
		if desc, err := proc.DescendantsTreeWithOptions(root, existing, opts); err == nil {
			// If StartWait() began while ps was in flight, discard this stale
			// pre-Wait snapshot so post-Wait orphans in a reused PGID can never
			// be recorded into t.tracked.
			if !hadUnreaped || (!t.waitStarted.Load() && !t.reaped.Load()) {
				liveNow := make(map[int]proc.Identity, len(desc))
				t.mu.Lock()
				for _, d := range desc {
					if d.PID > 1 && d.Start != "" {
						liveNow[d.PID] = d
						t.tracked[d.PID] = d
					}
				}
				t.live = liveNow
				t.mu.Unlock()
			}
		}
	}

	t.mu.Lock()
	all := make([]proc.Identity, 0, len(t.tracked))
	for _, d := range t.live {
		all = append(all, d)
	}
	for pid, d := range t.tracked {
		if _, isLive := t.live[pid]; !isLive {
			all = append(all, d)
		}
	}
	t.mu.Unlock()
	return all
}

// persistEscaped emits newly discovered escaped-PGID descendants via the bridge
// with currently-live descendants ordered strictly ahead of historical records
// so dead low-PID entries can never evict an active escaped child. It advances
// lastEmittedKey only after persistence succeeds.
func (t *ProcessTracker) persistEscaped() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	root := t.root
	liveEscaped := make([]proc.Identity, 0)
	histEscaped := make([]proc.Identity, 0)
	for pid, d := range t.tracked {
		if root.PGID > 0 && d.PGID == root.PGID {
			continue
		}
		if liveEntry, isLive := t.live[pid]; isLive && liveEntry.Start == d.Start {
			liveEscaped = append(liveEscaped, liveEntry)
		} else {
			histEscaped = append(histEscaped, d)
		}
	}
	slices.SortFunc(liveEscaped, func(a, b proc.Identity) int { return a.PID - b.PID })
	slices.SortFunc(histEscaped, func(a, b proc.Identity) int { return a.PID - b.PID })
	escaped := make([]proc.Identity, 0, len(liveEscaped)+len(histEscaped))
	escaped = append(escaped, liveEscaped...)
	escaped = append(escaped, histEscaped...)
	var key strings.Builder
	for i, d := range escaped {
		if i > 0 {
			key.WriteByte(',')
		}
		key.WriteString(strconv.Itoa(d.PID))
		key.WriteByte(':')
		key.WriteString(strconv.Itoa(d.PGID))
		key.WriteByte(':')
		key.WriteString(d.Start)
	}
	keyStr := key.String()
	needsEmit := len(escaped) > 0 && keyStr != t.lastEmittedKey
	gate := t.gate
	t.mu.Unlock()

	if !needsEmit || gate == nil {
		return nil
	}
	if err := gate.emitProcessDescendants(escaped); err != nil {
		return err
	}
	t.mu.Lock()
	t.lastEmittedKey = keyStr
	t.mu.Unlock()
	return nil
}

func (t *ProcessTracker) persistEscapedBounded(limit time.Duration) error {
	if t == nil {
		return nil
	}
	if limit <= 0 {
		return t.persistEscaped()
	}
	done := make(chan error, 1)
	go func() {
		done <- t.persistEscaped()
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return context.DeadlineExceeded
	}
}

// Snapshot inspects live descendants and persists any newly observed escaped
// descendants without advancing liveness.
func (t *ProcessTracker) Snapshot() []proc.Identity {
	all := t.snapshotInMemory()
	_ = t.persistEscaped()
	return all
}

func (t *ProcessTracker) rootAndOwned() (proc.Identity, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.root, t.owned
}

// TerminateNow snapshots descendants while the parent is still alive and forces
// immediate SIGSTOP -> re-verify -> SIGKILL teardown across the verified tree.
func (t *ProcessTracker) TerminateNow() error {
	return t.terminate(0)
}

// TerminateGraceful sends SIGTERM top-down and escalates to SIGSTOP -> re-verify
// -> SIGKILL if the verified process tree does not exit within grace.
func (t *ProcessTracker) TerminateGraceful(grace time.Duration) error {
	return t.terminate(grace)
}

func (t *ProcessTracker) terminate(grace time.Duration) error {
	if t == nil {
		return nil
	}
	t.sigMu.Lock()
	defer t.sigMu.Unlock()
	tracked := t.snapshotInMemory()
	root, _ := t.rootAndOwned()
	opts := t.treeOptions(root)
	var termErr error
	if root.PID > 0 || len(tracked) > 0 {
		termErr = proc.TerminateTreeWithOptions(root, tracked, grace, opts)
	}
	// Never send an unverified negative-PGID fallback. Only while cmd.Wait()
	// has not yet started (so the kernel still guarantees cmd.Process owns its
	// PID exclusively) and TerminateTreeWithOptions failed for a non-mismatch
	// reason (such as `ps` failure), kill ONLY the direct root process handle.
	if termErr != nil && !errors.Is(termErr, proc.ErrIdentityMismatch) && !errors.Is(termErr, proc.ErrOwnershipUnverified) && !t.waitStarted.Load() && !t.reaped.Load() && t.cmd != nil && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	return termErr
}

// Converge proves that neither the owned process group nor any verified
// descendant survives. Unverifiable or surviving processes yield
// FailureProcessUncertain so callers never replay beside a live child.
func (t *ProcessTracker) Converge() error {
	if t == nil {
		return nil
	}
	tracked := t.snapshotInMemory()
	t.sigMu.Lock()
	root, owned := t.rootAndOwned()
	opts := t.treeOptions(root)
	err := convergeProcessTreeWithOptions(t.cmd, root, owned, tracked, opts)
	t.sigMu.Unlock()
	if err != nil {
		t.snapshotInMemory()
		if persistErr := t.persistEscapedBounded(observerPersistGrace); persistErr != nil {
			return errors.Join(err, contract.NewUntrackedProcessFailure("escaped descendant ownership could not be persisted"))
		}
	}
	return err
}

// trackedPipeReader wraps an *os.File pipe read end and records whether real
// io.EOF or a read deadline was observed.
type trackedPipeReader struct {
	file        *os.File
	eofSeen     atomic.Bool
	deadlineHit atomic.Bool
}

func (r *trackedPipeReader) Read(p []byte) (int, error) {
	n, err := r.file.Read(p)
	if errors.Is(err, io.EOF) {
		r.eofSeen.Store(true)
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		r.deadlineHit.Store(true)
	}
	return n, err
}

type pipeEOFState int

const (
	pipeEOFClosed pipeEOFState = iota
	pipeEOFStillOpen
	pipeEOFUnverifiable
)

// probePipeEOF checks whether the write end of pipeR is genuinely closed after
// process cleanup. Unlike returning a boolean that hides deadline errors, it
// distinguishes closed, still-open, and unverifiable states.
func probePipeEOF(pipeR *os.File, wait time.Duration) pipeEOFState {
	if pipeR == nil {
		return pipeEOFClosed
	}
	if err := pipeR.SetReadDeadline(time.Now().Add(wait)); err != nil {
		return pipeEOFUnverifiable
	}
	defer func() { _ = pipeR.SetReadDeadline(time.Time{}) }()
	buf := make([]byte, 4096)
	var drained int
	const maxDrain = 64 * 1024
	for drained < maxDrain {
		n, err := pipeR.Read(buf)
		drained += n
		if errors.Is(err, io.EOF) {
			return pipeEOFClosed
		}
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return pipeEOFStillOpen
			}
			return pipeEOFUnverifiable
		}
	}
	// If exactly 64 KiB was buffered, do one extra read to see whether EOF
	// immediately follows rather than falsely reporting an open writer.
	var one [1]byte
	_, err := pipeR.Read(one[:])
	if errors.Is(err, io.EOF) {
		return pipeEOFClosed
	}
	if err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		return pipeEOFStillOpen
	}
	return pipeEOFUnverifiable
}

func unblockPipeRead(pipeR *os.File) {
	if pipeR == nil {
		return
	}
	if err := pipeR.SetReadDeadline(time.Now()); err != nil {
		_ = pipeR.Close()
	}
}

func unblockAndCloseStdin(stdin io.WriteCloser) {
	if stdin == nil {
		return
	}
	if f, ok := stdin.(*os.File); ok {
		_ = f.SetWriteDeadline(time.Now())
	}
	_ = stdin.Close()
}

func waitForParse(ctx context.Context, parseDone <-chan error, terminalCh <-chan struct{}, stdoutR *os.File, stdin io.WriteCloser, onTerminal func()) (streamErr error, postTerminalTimedOut bool, parseHung bool) {
	var postTimer *time.Timer
	var postC <-chan time.Time
	defer func() {
		if postTimer != nil {
			postTimer.Stop()
		}
	}()
	termCh := terminalCh
	awaitUnblocked := func(postTerm bool) (error, bool, bool) {
		unblockTimer := time.NewTimer(parseUnblockGrace)
		defer unblockTimer.Stop()
		select {
		case err := <-parseDone:
			return err, postTerm, false
		case <-unblockTimer.C:
			return nil, postTerm, true
		}
	}
	for {
		select {
		case err := <-parseDone:
			return err, false, false
		case <-termCh:
			termCh = nil
			postTimer = time.NewTimer(postTerminalDrainGrace)
			postC = postTimer.C
			if onTerminal != nil {
				onTerminal()
			}
		case <-postC:
			unblockPipeRead(stdoutR)
			return awaitUnblocked(true)
		case <-ctx.Done():
			drain := time.NewTimer(cancelStdoutDrainGrace)
			defer drain.Stop()
			select {
			case err := <-parseDone:
				return err, false, false
			case <-drain.C:
				unblockPipeRead(stdoutR)
				unblockAndCloseStdin(stdin)
				return awaitUnblocked(false)
			}
		}
	}
}

// ProcessHooks supplies CLI-specific stdin initialization, stdout stream
// parsing and exit-error wrapping to RunProcess without coupling bridge to any
// specific CLI protocol.
type ProcessHooks struct {
	// NeedsStdin requests an open stdin pipe passed to OnStart.
	NeedsStdin bool
	// OnStart runs immediately after cmd.Start (and before stdout parsing). It
	// returns an optional finish hook invoked right after ParseStdout returns
	// (before cmd.Wait) so bidirectional control channels can close cleanly and
	// report any protocol failure.
	OnStart func(stdin io.WriteCloser) (finish func() error, err error)
	// ParseStdout parses the CLI's stdout stream to completion.
	ParseStdout func(stdout io.Reader) error
	// WrapError optionally refines streamErr using captured stderr after wait.
	WrapError func(streamErr error, stderr string) error
}

// RunProcess launches cmd in its own process group, records process ownership,
// runs hooks.ParseStdout under cancellation/liveness bounds, converges the
// process tree on exit, verifies stdout/stderr EOF, and returns the joined typed error.
func RunProcess(ctx context.Context, cmd *exec.Cmd, gate *Bridge, live *Liveness, hooks ProcessHooks) error {
	if err := configureProcess(cmd); err != nil {
		return err
	}
	stderr := &boundedBuffer{limit: 8192, truncate: true}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return contract.NewFailure(contract.FailureProcess, "open native CLI output")
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutW.Close()
		_ = stdoutR.Close()
		return contract.NewFailure(contract.FailureProcess, "open native CLI error output")
	}
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	var stdin io.WriteCloser
	if hooks.NeedsStdin {
		stdin, err = cmd.StdinPipe()
		if err != nil {
			_ = stdoutW.Close()
			_ = stdoutR.Close()
			_ = stderrW.Close()
			_ = stderrR.Close()
			return contract.NewFailure(contract.FailureProcess, "open native CLI input")
		}
	}
	if err := cmd.Start(); err != nil {
		_ = stdoutW.Close()
		_ = stdoutR.Close()
		_ = stderrW.Close()
		_ = stderrR.Close()
		return contract.NewFailure(contract.FailureProcess, "start native CLI: executable unavailable")
	}
	_ = stdoutW.Close()
	_ = stderrW.Close()

	trackedStdout := &trackedPipeReader{file: stdoutR}
	trackedStderr := &trackedPipeReader{file: stderrR}
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		_, _ = io.Copy(stderr, trackedStderr)
	}()

	var parseHung bool
	var stderrHung bool
	defer func() {
		if !parseHung {
			_ = stdoutR.Close()
		}
		if !stderrHung {
			_ = stderrR.Close()
		}
	}()

	if live != nil {
		live.dispatched()
	}
	tracker := newProcessTracker(cmd, proc.Identity{}, false, gate)
	defer tracker.StopPolling()

	var joinCancel func()

	boundedWait := func(initialGrace time.Duration, escalate func() error) (error, bool) {
		waitDone := tracker.StartWait()
		finalGrace := cmd.WaitDelay + 2*time.Second
		if finalGrace < 3*time.Second {
			finalGrace = 3 * time.Second
		}
		if initialGrace > 0 {
			timer := time.NewTimer(initialGrace)
			select {
			case err := <-waitDone:
				timer.Stop()
				return err, false
			case <-timer.C:
				if escalate != nil {
					_ = escalate()
				}
			}
		}
		finalTimer := time.NewTimer(finalGrace)
		defer finalTimer.Stop()
		select {
		case err := <-waitDone:
			return err, false
		case <-finalTimer.C:
			return nil, true
		}
	}

	// finalize runs on every post-cmd.Start exit path to stop polling, converge
	// the verified process tree, and prove both stdout and stderr reached real
	// EOF. Each evidence check is collected independently and joined so a normal
	// tracked FailureProcessUncertain can never swallow untracked open-pipe or
	// hung-reader evidence.
	finalize := func(waitTimedOut bool, waitTimeoutMsg string) error {
		if joinCancel != nil {
			joinCancel()
		}
		tracker.StopPolling()
		var errs []error
		if err := tracker.Converge(); err != nil {
			errs = append(errs, err)
		}
		if waitTimedOut || parseHung {
			if waitTimeoutMsg == "" {
				waitTimeoutMsg = "native CLI process did not settle within bounded shutdown window"
			}
			errs = append(errs, contract.NewUntrackedProcessFailure("%s", waitTimeoutMsg))
		}
		if !parseHung && !trackedStdout.eofSeen.Load() {
			if state := probePipeEOF(stdoutR, 50*time.Millisecond); state != pipeEOFClosed {
				errs = append(errs, contract.NewUntrackedProcessFailure("native CLI stdout remained open after process cleanup; an escaped child may still be running"))
			}
		}
		stderrClosed := false
		select {
		case <-stderrDone:
			stderrClosed = trackedStderr.eofSeen.Load()
		case <-time.After(50 * time.Millisecond):
			unblockPipeRead(stderrR)
			select {
			case <-stderrDone:
				stderrClosed = trackedStderr.eofSeen.Load()
				if !stderrClosed && probePipeEOF(stderrR, 50*time.Millisecond) == pipeEOFClosed {
					stderrClosed = true
				}
			case <-time.After(500 * time.Millisecond):
				stderrHung = true
			}
		}
		if stderrHung || !stderrClosed {
			errs = append(errs, contract.NewUntrackedProcessFailure("native CLI stderr remained open after process cleanup; an escaped child may still be running"))
		}
		return errors.Join(errs...)
	}

	var finishStdin func() error
	if hooks.OnStart != nil {
		finishStdin, err = hooks.OnStart(stdin)
		if err != nil {
			_ = tracker.TerminateNow()
			_, waitTimedOut := boundedWait(0, nil)
			groupErr := finalize(waitTimedOut, "native CLI process did not exit after startup failure")
			if groupErr != nil {
				return errors.Join(groupErr, err)
			}
			return err
		}
		if finishStdin != nil {
			defer func() {
				if finishStdin != nil {
					_ = finishStdin()
				}
			}()
		}
	}
	joinCancel = watchCancel(ctx, func() { _ = tracker.TerminateNow() })
	defer joinCancel()
	identity, owned, err := inspectOwnership(cmd.Process.Pid, cmd.Path)
	if err != nil {
		_ = tracker.TerminateNow()
		_, waitTimedOut := boundedWait(0, nil)
		groupErr := finalize(waitTimedOut, "native CLI process did not exit after ownership check failure")
		if groupErr != nil {
			return errors.Join(groupErr, err)
		}
		return errors.Join(contract.NewUntrackedProcessFailure("native CLI process ownership could not be recorded"), err)
	}
	tracker.setIdentity(identity, owned)
	if owned {
		if err := gate.emit("native_process", map[string]any{"pid": identity.PID, "pgid": identity.PGID, "start": identity.Start, "executable": identity.Executable}); err != nil {
			_ = tracker.TerminateNow()
			_, waitTimedOut := boundedWait(0, nil)
			groupErr := finalize(waitTimedOut, "native CLI process did not exit after ownership observation failure")
			if groupErr != nil {
				return errors.Join(groupErr, err)
			}
			return err
		}
		tracker.StartPolling(descendantPollInterval)
	}

	terminalCh := make(chan struct{})
	var terminalSeen atomic.Bool
	var terminalOnce sync.Once
	if gate != nil {
		gate.setTerminalHook(func() {
			terminalSeen.Store(true)
			terminalOnce.Do(func() { close(terminalCh) })
		})
		defer gate.setTerminalHook(nil)
	}

	var streamErr error
	var postTerminalTimedOut bool
	if hooks.ParseStdout != nil {
		parseDone := make(chan error, 1)
		go func() {
			parseDone <- hooks.ParseStdout(trackedStdout)
		}()
		streamErr, postTerminalTimedOut, parseHung = waitForParse(ctx, parseDone, terminalCh, stdoutR, stdin, func() {
			// Refresh descendants asynchronously in memory only so terminal-frame
			// handling never blocks postTimer or waits on persistence mutexes.
			go func() { _ = tracker.snapshotInMemory() }()
		})
	}
	if finishStdin != nil {
		finish := finishStdin
		finishStdin = nil
		if controlErr := finish(); controlErr != nil && streamErr == nil {
			streamErr = controlErr
		}
	}
	if streamErr != nil || parseHung {
		_ = tracker.TerminateNow()
	}

	// Single-owner cmd.Wait() with bounded escalation across every exit path:
	// terminal-seen (even if stdout closed early), cancellation, parse error,
	// or normal EOF.
	var waitErr error
	var waitTimedOut bool
	switch {
	case (terminalSeen.Load() || postTerminalTimedOut) && streamErr == nil && !parseHung && ctx.Err() == nil:
		waitErr, waitTimedOut = boundedWait(postTerminalExitGrace, func() error {
			return tracker.TerminateGraceful(processGroupGrace)
		})
	case ctx.Err() != nil || streamErr != nil || parseHung:
		waitGrace := cmd.WaitDelay + time.Second
		if waitGrace < 2*time.Second {
			waitGrace = 2 * time.Second
		}
		waitErr, waitTimedOut = boundedWait(waitGrace, tracker.TerminateNow)
	default:
		waitDone := tracker.StartWait()
		select {
		case waitErr = <-waitDone:
		case <-ctx.Done():
			_ = tracker.TerminateNow()
			finalTimer := time.NewTimer(cmd.WaitDelay + 2*time.Second)
			select {
			case waitErr = <-waitDone:
				finalTimer.Stop()
			case <-finalTimer.C:
				waitTimedOut = true
			}
		}
	}

	groupErr := finalize(waitTimedOut, "")
	if hooks.WrapError != nil {
		streamErr = hooks.WrapError(streamErr, stderr.String())
	}
	return streamFailure(ctx.Err(), groupErr, streamErr, waitErr)
}

// streamFailure joins the independent results of one stream process. A
// cancellation explains its own wait/stdio noise, so only a confirmed protocol
// failure survives next to ctxErr; an uncancelled wait error becomes a typed
// process failure instead of leaking raw stdio text into the workflow.
func streamFailure(ctxErr, groupErr, streamErr, waitErr error) error {
	if groupErr != nil {
		if ctxErr != nil {
			// The cancellation terminated the process itself; the resulting wait
			// and unconfirmed stdio errors are not independent evidence.
			if confirmedStreamFailure(streamErr) {
				return errors.Join(groupErr, ctxErr, streamErr)
			}
			return errors.Join(groupErr, ctxErr)
		}
		return errors.Join(groupErr, streamErr, waitFailure(waitErr))
	}
	if ctxErr != nil {
		// A cancellation must not mask a failure proven by explicit protocol
		// fields, but EOF/stdio errors it caused stay out of the result.
		if confirmedStreamFailure(streamErr) {
			return errors.Join(ctxErr, streamErr)
		}
		return ctxErr
	}
	if streamErr != nil {
		return streamErr
	}
	return waitFailure(waitErr)
}

func waitFailure(err error) error {
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return contract.NewFailure(contract.FailureProcess, "native CLI exited unsuccessfully (code %d); check its connection settings and model availability", exit.ExitCode())
	}
	return contract.NewFailure(contract.FailureProcess, "native CLI process did not settle")
}

func confirmedStreamFailure(err error) bool {
	var failure *contract.Failure
	return errors.As(err, &failure) && failure.IsConfirmed()
}

// convergeProcessGroup proves that no member of the group or descendant tree
// started by this invocation survives. A leader exiting normally proves
// nothing: a child can keep the group or a detached PTY group alive after
// closing the output pipes.
func convergeProcessGroup(cmd *exec.Cmd, identity proc.Identity, recorded bool) error {
	opts := proc.TreeOptions{RootReaped: cmd != nil && cmd.ProcessState != nil}
	return convergeProcessTreeWithOptions(cmd, identity, recorded, nil, opts)
}

func convergeProcessTreeWithOptions(cmd *exec.Cmd, identity proc.Identity, recorded bool, tracked []proc.Identity, opts proc.TreeOptions) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	root := proc.Identity{PID: pid, PGID: pid}
	if recorded {
		if identity.PGID <= 0 || identity.PGID != pid {
			return contract.NewUntrackedProcessFailure("native CLI process group ownership cannot be verified")
		}
		root = identity
	}
	alive, err := proc.TreeAliveWithOptions(root, tracked, opts)
	if err != nil {
		if errors.Is(err, proc.ErrIdentityMismatch) {
			return contract.NewUntrackedProcessFailure("native CLI process identity changed before its group could be verified")
		}
		if errors.Is(err, proc.ErrOwnershipUnverified) {
			return contract.NewUntrackedProcessFailure("native CLI process group ownership cannot be verified")
		}
		return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process group state could not be verified")
	}
	if !alive {
		return nil
	}
	termErr := proc.TerminateTreeWithOptions(root, tracked, processGroupGrace, opts)
	alive, err = proc.TreeAliveWithOptions(root, tracked, opts)
	if errors.Is(termErr, proc.ErrIdentityMismatch) || errors.Is(termErr, proc.ErrOwnershipUnverified) || errors.Is(err, proc.ErrIdentityMismatch) || errors.Is(err, proc.ErrOwnershipUnverified) {
		return contract.NewUntrackedProcessFailure("native CLI process group ownership could not be verified during cleanup")
	}
	if termErr != nil || err != nil || alive {
		return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process group cleanup could not be verified")
	}
	return nil
}

// inspectOwnership reports whether a started process is still owned. A CLI that
// exited before the check cannot leak, so its buffered output and exit status
// must still be read instead of being replaced by an ownership error.
func inspectOwnership(pid int, executable string) (proc.Identity, bool, error) {
	identity, err := proc.Inspect(pid)
	identity.Executable = executable
	if errors.Is(err, proc.ErrNotRunning) {
		return proc.Identity{}, false, nil
	}
	if err != nil {
		return proc.Identity{}, false, err
	}
	return identity, true, nil
}

// activityTracker dedupes validated output by protocol identity without
// retaining text. The message currently being streamed is pinned, so its block
// and tool state cannot be cleared while it is active. Completed messages and
// exact frame identities live in bounded recent caches.
//
// Protocol assumption: each CLI emits updates for the active message followed,
// at most, by exact retransmissions of completed frames; updates are treated
// as append-only snapshots. An exact replay of a completed item is detected
// while it is still in the recent cache. With fixed memory a replay older than
// that cache cannot be distinguished from new output, so it is accepted rather
// than dropped; an absolute guarantee needs a persistent per-run identity index
// (run ID + item UUID + block index + content hash) consulted before emitting.
type activityTracker struct {
	activeID  string
	active    *itemActivity
	recent    map[string]*itemActivity
	order     []string
	head      int
	frames    map[string][32]byte
	frameOrd  []string
	frameHead int
}

type itemActivity struct {
	text   map[int][32]byte
	tools  map[string]bool
	frame  [32]byte
	framed bool
}

const activityItems = 4096

func newActivityTracker() *activityTracker {
	return &activityTracker{recent: map[string]*itemActivity{}, frames: map[string][32]byte{}}
}

func newItemActivity() *itemActivity {
	return &itemActivity{text: map[int][32]byte{}, tools: map[string]bool{}}
}

// item pins the currently streamed identity; switching identity completes the
// previous message into the bounded recent cache.
func (a *activityTracker) item(id string) *itemActivity {
	if a.active != nil && a.activeID == id {
		return a.active
	}
	if state, ok := a.recent[id]; ok {
		return state
	}
	if a.active != nil {
		a.recent[a.activeID] = a.active
		a.order = append(a.order, a.activeID)
		for len(a.recent) > activityItems {
			delete(a.recent, a.order[a.head])
			a.head++
		}
		if a.head > activityItems {
			a.order = append([]string(nil), a.order[a.head:]...)
			a.head = 0
		}
	}
	a.activeID, a.active = id, newItemActivity()
	return a.active
}

// newBlockText reports whether a content block at a stable index carries new
// text. Two identical blocks in one message have distinct indexes and both
// survive; a replayed update repeats the index and the hash.
func (a *activityTracker) newBlockText(item string, index int, text string) bool {
	state := a.item(item)
	hash := sha256.Sum256([]byte(text))
	if seen, ok := state.text[index]; ok && seen == hash {
		return false
	}
	state.text[index] = hash
	return true
}

// newText is the whole-item variant used by adapters whose items expose a
// single mutable text field.
func (a *activityTracker) newText(item, text string) bool {
	return a.newBlockText(item, -1, text)
}

func (a *activityTracker) newTool(item, call string) bool {
	state := a.item(item)
	if state.tools[call] {
		return false
	}
	state.tools[call] = true
	return true
}

// duplicate reports whether this exact protocol frame was already seen for the
// item identity. Different calls or items remain distinct even with equal text.
func (a *activityTracker) duplicate(item string, raw []byte) bool {
	state := a.item(item)
	hash := sha256.Sum256(raw)
	if state.framed && state.frame == hash {
		return true
	}
	state.frame, state.framed = hash, true
	return false
}

// duplicateFrame dedupes top-level stream envelopes by their event identity.
// An empty identity cannot prove a replay and is always accepted.
func (a *activityTracker) duplicateFrame(id string, raw []byte) bool {
	if id == "" {
		return false
	}
	hash := sha256.Sum256(raw)
	if seen, ok := a.frames[id]; ok && seen == hash {
		return true
	}
	if _, ok := a.frames[id]; !ok {
		a.frameOrd = append(a.frameOrd, id)
		for len(a.frames) > activityItems {
			delete(a.frames, a.frameOrd[a.frameHead])
			a.frameHead++
		}
		if a.frameHead > activityItems {
			a.frameOrd = append([]string(nil), a.frameOrd[a.frameHead:]...)
			a.frameHead = 0
		}
	}
	a.frames[id] = hash
	return false
}

// Streaming CLIs can emit thousands of partial events per research step;
// per-frame bytes stay bounded, but cumulative counts are statistics only.
var sessionPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// suspiciousToolAction keeps unknown protocol extensions from hiding an action.
func suspiciousToolAction(line []byte) bool {
	lower := bytes.ToLower(line)
	if bytes.Contains(lower, []byte(`"mcp__`)) || bytes.Contains(lower, []byte(`"functioncall"`)) {
		return true
	}
	var value any
	if json.Unmarshal(line, &value) != nil {
		return false
	}
	return containsAction(value, "")
}

func containsAction(value any, key string) bool {
	switch current := value.(type) {
	case map[string]any:
		if _, hasName := current["name"].(string); hasName {
			if _, hasInput := current["input"]; hasInput {
				return true
			}
			if _, hasArguments := current["arguments"]; hasArguments {
				return true
			}
			if _, hasParameters := current["parameters"]; hasParameters {
				return true
			}
		}
		for name, child := range current {
			lower := strings.ToLower(name)
			if actionKey(lower) {
				return true
			}
			if lower == "type" {
				if text, ok := child.(string); ok && actionWord(text) {
					return true
				}
			}
			if containsAction(child, lower) {
				return true
			}
		}
	case []any:
		for _, child := range current {
			if containsAction(child, key) {
				return true
			}
		}
	case string:
		if key == "type" && actionWord(current) {
			return true
		}
	}
	return false
}

func actionKey(key string) bool {
	return strings.Contains(key, "tool") || strings.Contains(key, "command") || strings.Contains(key, "function_call") || key == "call_id" || strings.Contains(key, "permission") || strings.Contains(key, "approval") || strings.Contains(key, "sandbox") || strings.Contains(key, "patch") || key == "exec" || key == "shell"
}

func actionWord(word string) bool {
	lower := strings.ToLower(word)
	return strings.Contains(lower, "tool") || strings.Contains(lower, "command") || strings.Contains(lower, "shell") || strings.Contains(lower, "exec") || strings.Contains(lower, "permission") || strings.Contains(lower, "approval") || strings.Contains(lower, "sandbox") || strings.Contains(lower, "patch") || strings.Contains(lower, "functioncall") || strings.Contains(lower, "function_call")
}
