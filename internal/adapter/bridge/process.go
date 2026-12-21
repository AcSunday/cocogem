package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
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

// stdoutCancelGrace gives ParseStdout a brief window after process-tree
// termination to drain already-buffered terminal/error frames before force-
// closing the read end of stdout to unblock a stuck pipe.
const stdoutCancelGrace = 250 * time.Millisecond

// postParseWaitGrace bounds how long RunProcess waits for a CLI leader to exit
// on its own after stdout parsing returns before terminating its process tree.
const postParseWaitGrace = 2 * time.Second

type processTracker struct {
	mu          sync.Mutex
	identity    proc.Identity
	owned       bool
	descendants map[int]proc.Identity
}

func newProcessTracker() *processTracker {
	return &processTracker{descendants: map[int]proc.Identity{}}
}

func (t *processTracker) setIdentity(id proc.Identity, owned bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.identity = id
	t.owned = owned
}

func (t *processTracker) record(list []proc.Identity) {
	if len(list) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, d := range list {
		if d.PID <= 0 {
			continue
		}
		if _, ok := t.descendants[d.PID]; !ok {
			t.descendants[d.PID] = d
		}
	}
}

func (t *processTracker) capture(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return
	}
	t.mu.Lock()
	id, owned := t.identity, t.owned
	t.mu.Unlock()
	root := proc.Identity{PID: cmd.Process.Pid, PGID: cmd.Process.Pid}
	if owned {
		root = id
	}
	if list, err := proc.Descendants(root); err == nil {
		t.record(list)
	}
}

func (t *processTracker) terminate(cmd *exec.Cmd) {
	t.mu.Lock()
	id, owned := t.identity, t.owned
	t.mu.Unlock()
	t.record(terminateProcessTree(cmd, id, owned))
}

func (t *processTracker) snapshot() []proc.Identity {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.descendants) == 0 {
		return nil
	}
	out := make([]proc.Identity, 0, len(t.descendants))
	for _, d := range t.descendants {
		out = append(out, d)
	}
	return out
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
// process group on exit, and returns the joined typed error.
func RunProcess(ctx context.Context, cmd *exec.Cmd, gate *Bridge, live *Liveness, hooks ProcessHooks) error {
	if err := configureProcess(cmd); err != nil {
		return err
	}
	stderr := &boundedBuffer{limit: 8192, truncate: true}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return contract.NewFailure(contract.FailureProcess, "open native CLI output")
	}
	var stdin io.WriteCloser
	if hooks.NeedsStdin {
		stdin, err = cmd.StdinPipe()
		if err != nil {
			return contract.NewFailure(contract.FailureProcess, "open native CLI input")
		}
	}
	if err := cmd.Start(); err != nil {
		return contract.NewFailure(contract.FailureProcess, "start native CLI: executable unavailable")
	}
	if live != nil {
		live.dispatched()
	}
	tracker := newProcessTracker()
	var finishStdin func() error
	if hooks.OnStart != nil {
		finishStdin, err = hooks.OnStart(stdin)
		if err != nil {
			tracker.terminate(cmd)
			_ = cmd.Wait()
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
	parseDone := make(chan struct{})
	var closeParseDone sync.Once
	markParseDone := func() { closeParseDone.Do(func() { close(parseDone) }) }
	joinCancel := watchCancel(ctx, func() {
		tracker.terminate(cmd)
		select {
		case <-parseDone:
		case <-time.After(stdoutCancelGrace):
			_ = stdout.Close()
		}
	})
	defer joinCancel()
	// Defer markParseDone after joinCancel so LIFO unblocks watchCancel first on early returns.
	defer markParseDone()
	identity, owned, err := inspectOwnership(cmd.Process.Pid, cmd.Path)
	if err != nil {
		markParseDone()
		tracker.terminate(cmd)
		_ = cmd.Wait()
		joinCancel()
		if groupErr := convergeProcessTree(cmd, proc.Identity{}, false, tracker.snapshot()); groupErr != nil {
			return errors.Join(groupErr, err)
		}
		return errors.Join(contract.NewFailure(contract.FailureProcessUncertain, "native CLI process ownership could not be recorded"), err)
	}
	tracker.setIdentity(identity, owned)
	if owned {
		if err := gate.emit("native_process", map[string]any{"pid": identity.PID, "pgid": identity.PGID, "start": identity.Start, "executable": identity.Executable}); err != nil {
			markParseDone()
			tracker.terminate(cmd)
			_ = cmd.Wait()
			joinCancel()
			if groupErr := convergeProcessTree(cmd, identity, true, tracker.snapshot()); groupErr != nil {
				return errors.Join(groupErr, err)
			}
			return err
		}
	}
	var streamErr error
	if hooks.ParseStdout != nil {
		streamErr = hooks.ParseStdout(stdout)
	}
	markParseDone()
	if finishStdin != nil {
		finish := finishStdin
		finishStdin = nil
		if controlErr := finish(); controlErr != nil && streamErr == nil {
			streamErr = controlErr
		}
	}
	tracker.capture(cmd)
	if streamErr != nil {
		tracker.terminate(cmd)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-time.After(postParseWaitGrace):
		tracker.terminate(cmd)
		waitErr = <-waitDone
	}
	joinCancel()
	groupErr := convergeProcessTree(cmd, identity, owned, tracker.snapshot())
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

// convergeProcessGroup proves that no member of the group started by this
// invocation survives. A leader exiting normally proves nothing: a child can
// keep the group after closing the output pipes.
func convergeProcessGroup(cmd *exec.Cmd, identity proc.Identity, recorded bool) error {
	return convergeProcessTree(cmd, identity, recorded, nil)
}

func convergeProcessTree(cmd *exec.Cmd, identity proc.Identity, recorded bool, descendants []proc.Identity) error {
	pid := cmd.Process.Pid
	pgid := pid
	if recorded {
		if identity.PGID <= 0 || identity.PGID != pid {
			return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process group ownership cannot be verified")
		}
		pgid = identity.PGID
	}
	members, err := proc.GroupMembers(pgid)
	if err != nil {
		return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process group state could not be verified")
	}
	if len(members) == 0 && len(descendants) == 0 {
		return nil
	}
	target := proc.Identity{}
	if len(members) > 0 {
		if recorded {
			// A live pid with a different start time is no longer this attempt;
			// never signal whatever group now happens to use that number.
			if current, err := proc.Inspect(pid); err != nil && !errors.Is(err, proc.ErrNotRunning) {
				return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process identity could not be verified")
			} else if err == nil && current.Start != identity.Start {
				return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process identity changed before its group could be verified")
			}
			target = identity
		} else {
			// Setpgid makes the started pid the group id even after the leader exits.
			target = proc.Identity{PID: pid, PGID: pgid}
		}
	}
	if err := proc.TerminateWithDescendants(target, descendants, processGroupGrace); err != nil {
		return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process group cleanup could not be verified")
	}
	if len(members) > 0 {
		if alive, err := proc.GroupAlive(pgid); err != nil || alive {
			return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process group cleanup could not be verified")
		}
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
