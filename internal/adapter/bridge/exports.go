// Package bridge provides shared loopback MCP JSON-RPC, gate approval,
// egress proxy, liveness watchdog, process supervision and session helpers for
// all native CLI drivers.
package bridge

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
)

// Exported type aliases expose the bridge runtime cleanly to CLI driver
// subpackages (claude, codex, agy, pi, opencode) and probe without rewriting
// internal bridge implementation or tests.
type (
	Bridge              = bridge
	Liveness            = liveness
	NativeApprover      = nativeApprover
	NativeAuthorization = nativeAuthorization
	GateBroker          = gateBroker
	GateRequest         = gateRequest
	GateDecision        = gateDecision
	GateCall            = gateCall
	EgressProxy         = egressProxy
	ModelGateway        = modelGateway
	TokenUsage          = tokenUsage
	TextStreams         = textStreams
	ActivityTracker     = activityTracker
	BoundedBuffer       = boundedBuffer
	ByteCounter         = byteCounter
	HardlinkScan        = hardlinkScan
)

const (
	MaxCLIFrameBytes       = maxCLIFrameBytes
	MaxObservationBytes    = maxObservationBytes
	MaxTextStreamStates    = maxTextStreamStates
	HostToolDeadline       = hostToolDeadline
	ActivityItems          = activityItems
	ActivityInterval       = activityInterval
	ActivityTextDelta      = activityTextDelta
	ActivityReasoning      = activityReasoning
	ActivityPermissionWait = activityPermissionWait
	NativeRead             = nativeRead
	NativeGlob             = nativeGlob
	NativeGrep             = nativeGrep
	NativeWebFetch         = nativeWebFetch
	NativeWebSearch        = nativeWebSearch
	NativeCodexWeb         = nativeCodexWeb
	NativeCodexCommand     = nativeCodexCommand
	NativeCodexFile        = nativeCodexFile
	NativeCodexImage       = nativeCodexImage
	NativeBash             = nativeBash
	NativeWrite            = nativeWrite
	NativeEdit             = nativeEdit
)

var (
	ClaudeNativeNames     = claudeNativeNames
	ClaudeAutonomousNames = claudeAutonomousNames
	ClaudeFullAccessNames = claudeFullAccessNames
	SessionPattern        = sessionPattern
)

// --- Bridge ---

func New(ctx context.Context, tools []contract.Tool, execute contract.Execute, observe contract.Observe) (*Bridge, error) {
	return newBridge(ctx, tools, execute, observe)
}

// NewFake constructs an unstarted Bridge with synthetic addr/token for unit tests.
func NewFake(addr, token string, sb *sandbox.Native) *Bridge {
	return &bridge{addr: addr, token: token, sandbox: sb}
}

func (b *bridge) Context() context.Context          { return b.ctx }
func (b *bridge) Addr() string                      { return b.addr }
func (b *bridge) URL() string                       { return b.url() }
func (b *bridge) PluginURL() string                 { return b.pluginURL() }
func (b *bridge) Token() string                     { return b.token }
func (b *bridge) PluginToken() string               { return b.pluginToken }
func (b *bridge) PluginTokenFile() string           { return b.pluginTokenFile }
func (b *bridge) SetPluginTokenFile(path string)    { b.pluginTokenFile = path }
func (b *bridge) Close()                            { b.close() }
func (b *bridge) Failure() error                    { return b.failure() }
func (b *bridge) SetStop(cancel context.CancelFunc) { b.stop = cancel }
func (b *bridge) SetClock(fn func() time.Time)      { b.now = fn }
func (b *bridge) SetTrustedNative(v bool)           { b.trustedNative = v }
func (b *bridge) TrustedNative() bool               { return b.trustedNative }
func (b *bridge) SetRequired(tools []string)        { b.setRequired(tools) }
func (b *bridge) SetNative(names []string)          { b.setNative(names) }
func (b *bridge) SetSession(mode, id string, mgd bool) {
	b.sessionMode, b.sessionID, b.managedSession = mode, id, mgd
}
func (b *bridge) SessionMode() string                         { return b.sessionMode }
func (b *bridge) SessionID() string                           { return b.sessionID }
func (b *bridge) ManagedSession() bool                        { return b.managedSession }
func (b *bridge) SetReadOnly(v bool)                          { b.readOnly = v }
func (b *bridge) ReadOnly() bool                              { return b.readOnly }
func (b *bridge) SetReportsEveryTool(v bool)                  { b.reportsEveryTool = v }
func (b *bridge) SetLiveness(l *Liveness)                     { b.live = l }
func (b *bridge) SetApprover(a *NativeApprover)               { b.approver = a }
func (b *bridge) Approver() *NativeApprover                   { return b.approver }
func (b *bridge) SetSandbox(sb *sandbox.Native)               { b.sandbox = sb }
func (b *bridge) Sandbox() *sandbox.Native                    { return b.sandbox }
func (b *bridge) SetNativeBoundary(v bool)                    { b.nativeBoundary = v }
func (b *bridge) NativeBoundary() bool                        { return b.nativeBoundary }
func (b *bridge) CWD() string                                 { return b.cwd }
func (b *bridge) SetCWD(dir string)                           { b.cwd = dir }
func (b *bridge) NativeFullAccess() bool                      { return b.nativeFullAccess }
func (b *bridge) SetNativeFullAccess(v bool)                  { b.nativeFullAccess = v }
func (b *bridge) HasSchema(name string) bool                  { return b.schemas[name] != nil }
func (b *bridge) SetModelGateway(g *ModelGateway)             { b.modelGateway = g }
func (b *bridge) ModelGateway() *ModelGateway                 { return b.modelGateway }
func (b *bridge) AllowedToolName(name string) bool            { return b.allowedToolName(name) }
func (b *bridge) NativeAllowed(name string) bool              { return b.nativeAllowed(name) }
func (b *bridge) ConfirmTools(names []string, p string) error { return b.confirmTools(names, p) }
func (b *bridge) RequireTools() error                         { return b.requireTools() }
func (b *bridge) Notice(kind, detail string) error            { return b.notice(kind, detail) }
func (b *bridge) NoteTool()                                   { b.noteTool() }
func (b *bridge) ToolFree() bool                              { return b.toolFree() }
func (b *bridge) MarkTerminal()                               { b.markTerminal() }
func (b *bridge) EmitProcessDescendants(desc []proc.Identity) error {
	return b.emitProcessDescendants(desc)
}
func (b *bridge) AcknowledgeSession(exec, id, cwd string) error {
	return b.acknowledgeSession(exec, id, cwd)
}
func (b *bridge) Emit(kind string, data map[string]any) error { return b.emit(kind, data) }
func (b *bridge) Activity(kind string) error                  { return b.activity(kind) }
func (b *bridge) RecordUsage(u TokenUsage) error              { return b.recordUsage(u) }
func (b *bridge) SetCumulativeUsage(input, output, cacheRead, cacheCreate int, costUSD float64, costKnown, usageKnown bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inputTokens, b.outputTokens = input, output
	b.cacheReadTokens, b.cacheCreationTokens = cacheRead, cacheCreate
	if costKnown {
		b.reportedCostUSD = costUSD
		b.costKnown = true
	}
	b.usageKnown = usageKnown
}
func (b *bridge) UsageSnapshot() (input, output, cacheRead, cacheCreate int, costUSD float64, costKnown, usageKnown bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.inputTokens, b.outputTokens, b.cacheReadTokens, b.cacheCreationTokens, b.reportedCostUSD, b.costKnown, b.usageKnown
}
func ValidCost(cost *float64) bool             { return validCost(cost) }
func FirstIntPtr(values ...*int) *int          { return firstIntPtr(values...) }
func (b *bridge) EmitUsage() error             { return b.emitUsage() }
func (b *bridge) Tools() []contract.Tool       { return b.tools }
func (b *bridge) Call(raw json.RawMessage) any { return b.call(raw) }
func (b *bridge) RecordRepeat(name string, args json.RawMessage) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.recordRepeatLocked(name, args)
}
func (b *bridge) ExecuteHostTool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	return b.execute(ctx, name, args)
}

// --- Liveness ---

func NewLiveness(ctx context.Context, cancel context.CancelFunc, observe contract.Observe, first, stall time.Duration, action string) *Liveness {
	return newLiveness(ctx, cancel, observe, first, stall, action)
}

func (l *liveness) Start()                             { l.start() }
func (l *liveness) Stop()                              { l.stop() }
func (l *liveness) Dispatched()                        { l.dispatched() }
func (l *liveness) Valid(kind string)                  { l.valid(kind) }
func (l *liveness) FirstResponse()                     { l.firstResponse() }
func (l *liveness) Notice(eventType string)            { l.notice(eventType) }
func (l *liveness) ToolStarted(limit ...time.Duration) { l.toolStarted(limit...) }
func (l *liveness) ToolFinished()                      { l.toolFinished() }
func (l *liveness) Failure() error                     { return l.failure() }
func (l *liveness) SetClock(fn func() time.Time)       { l.now = fn }
func (l *liveness) Check() bool                        { return l.check() }
func (l *liveness) SetStarted(t time.Time)             { l.mu.Lock(); l.started = t; l.mu.Unlock() }
func (l *liveness) SetLastProgress(t time.Time)        { l.mu.Lock(); l.lastProgress = t; l.mu.Unlock() }
func (l *liveness) State() (firstSeen bool, lastProgress time.Time, lastType string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.firstSeen, l.lastProgress, l.lastType
}

// --- NativeApprover ---

func NewNativeApprover(gate *Bridge, live *Liveness, req contract.Request, adapter string, sb *sandbox.Native) *NativeApprover {
	return newNativeApprover(gate, live, req, adapter, sb)
}

func (a *nativeApprover) SetDangerousPaths(paths []string) { a.setDangerousPaths(paths) }
func (a *nativeApprover) Authorize(ctx context.Context, callID, name string, input json.RawMessage, reason string) (NativeAuthorization, error) {
	return a.authorize(ctx, callID, name, input, reason)
}
func (a *nativeApprover) AuthorizeExternal(ctx context.Context, method, target, digest string) (bool, string) {
	return a.authorizeExternal(ctx, method, target, digest)
}
func (a *nativeApprover) Wait(ctx context.Context, req contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
	return a.wait(ctx, req)
}
func (a *nativeApprover) PendingEvent(req contract.NativePermissionRequest, targets []string) error {
	return a.pendingEvent(req, targets)
}
func (a *nativeApprover) ResolvedEvent(req contract.NativePermissionRequest, allowed bool, detail string) error {
	return a.resolvedEvent(req, allowed, detail)
}
func (a *nativeApprover) Sandbox() *sandbox.Native { return a.sandbox }
func (a *nativeApprover) Roots() []string          { return a.roots }
func (a *nativeApprover) Mode() string             { return a.mode }
func (a *nativeApprover) FullAccess() bool         { return a.mode == "full_access" }
func (a *nativeApprover) Adapter() string          { return a.adapter }

func ClassifyNativeCall(name string, input json.RawMessage, cwd string, roots []string) (action, primary string, targets []string, network bool) {
	return classifyNativeCall(name, input, cwd, roots)
}

func FirstOutside(targets, roots []string) string { return firstOutside(targets, roots) }

// --- GateBroker ---

func NewGateBroker(approver *NativeApprover, sb *sandbox.Native, staging, cwd, adapter string) (*GateBroker, error) {
	return newGateBroker(approver, sb, staging, cwd, adapter)
}

func (b *gateBroker) URL() string                     { return b.url() }
func (b *gateBroker) Addr() string                    { return b.listener.Addr().String() }
func (b *gateBroker) Token() string                   { return b.token }
func (b *gateBroker) Close()                          { b.close() }
func (b *gateBroker) SetFullAccess(v bool)            { b.fullAccess = v }
func (b *gateBroker) FullAccess() bool                { return b.fullAccess }
func (b *gateBroker) Approver() *NativeApprover       { return b.approver }
func (b *gateBroker) Sandbox() *sandbox.Native        { return b.sandbox }
func (b *gateBroker) CWD() string                     { return b.cwd }
func (b *gateBroker) Staging() string                 { return b.staging }
func (b *gateBroker) Authorized(r *http.Request) bool { return b.authorized(r) }
func (b *gateBroker) Authorize(ctx context.Context, req GateRequest) GateDecision {
	return b.authorize(ctx, req)
}
func (b *gateBroker) Finalize(callID string, isError bool) error { return b.finalize(callID, isError) }

func WriteGateJSON(w http.ResponseWriter, value any) { writeGateJSON(w, value) }

func ClassifyNativeCallForGate(adapter, name string, input json.RawMessage, cwd string) (GateCall, error) {
	return classifyNativeCallForGate(adapter, name, input, cwd)
}
func IsHostMCPToolName(name string) bool { return isHostMCPToolName(name) }
func RewriteNativePath(input json.RawMessage, key, path string) (json.RawMessage, error) {
	return rewriteNativePath(input, key, path)
}
func GateScopeTarget(call GateCall) string { return gateScopeTarget(call) }
func (c GateCall) IsNetwork() bool         { return c.Spec.network }
func (c GateCall) HasTargetSpec() bool     { return len(c.Spec.pathKeys) > 0 || c.Spec.commandKey != "" }
func LoopbackNoProxyEnv(existingNoProxy string) map[string]string {
	return loopbackNoProxyEnv(existingNoProxy)
}

// --- EgressProxy & ModelGateway ---

func NewEgressProxy(onBlock func(host, method string)) (*EgressProxy, error) {
	return newEgressProxy(onBlock)
}
func (p *egressProxy) URL() string                           { return p.url() }
func (p *egressProxy) Addr() string                          { return p.addr() }
func (p *egressProxy) Close()                                { p.close() }
func (p *egressProxy) SetUpstreamProxy(raw string) error     { return p.setUpstreamProxy(raw) }
func (p *egressProxy) CAPEM() []byte                         { return p.caPEM }
func (p *egressProxy) SetAllowTest(v bool)                   { p.allowTest = v }
func (p *egressProxy) SetUpstreamRoots(roots *x509.CertPool) { p.upstreamRoots = roots }
func (p *egressProxy) SetApprove(fn func(ctx context.Context, method, target, digest string) (bool, string)) {
	p.approve = fn
}

func WireHostEgressApproval(proxy *EgressProxy, gate *Bridge) { wireHostEgressApproval(proxy, gate) }

func NewModelGateway(baseURL, upstreamProxy string) (*ModelGateway, error) {
	return newModelGateway(baseURL, upstreamProxy)
}
func (g *modelGateway) URL() string  { return g.url() }
func (g *modelGateway) Addr() string { return g.addr() }
func (g *modelGateway) Close()       { g.close() }

// --- Stream & Activity ---

func NewTextStreams() *TextStreams                            { return newTextStreams() }
func (s *textStreams) BlockType(key string) string            { return s.blockType(key) }
func (s *textStreams) SetBlockType(key, blockType string)     { s.setBlockType(key, blockType) }
func (s *textStreams) Delta(key, text string) (string, error) { return s.delta(key, text) }
func (s *textStreams) SnapshotUnchecked(key, text string) (string, error) {
	return s.snapshotUnchecked(key, text)
}
func (s *textStreams) Covers(key, text string) (bool, bool) { return s.covers(key, text) }
func (s *textStreams) Restart(key string)                   { s.restart(key) }
func (s *textStreams) Authoritative(key, text string) (string, bool, error) {
	return s.authoritative(key, text)
}

func NewActivityTracker() *ActivityTracker { return newActivityTracker() }
func (a *activityTracker) NewBlockText(item string, index int, text string) bool {
	return a.newBlockText(item, index, text)
}
func (a *activityTracker) NewText(item, text string) bool         { return a.newText(item, text) }
func (a *activityTracker) NewTool(item, call string) bool         { return a.newTool(item, call) }
func (a *activityTracker) Duplicate(item string, raw []byte) bool { return a.duplicate(item, raw) }
func (a *activityTracker) DuplicateFrame(id string, raw []byte) bool {
	return a.duplicateFrame(id, raw)
}

// --- Process & Hardlinks & Native Tools ---

func NewBoundedBuffer(limit int, truncate bool) *BoundedBuffer {
	return &boundedBuffer{limit: limit, truncate: truncate}
}
func RunProbe(ctx context.Context, cmd *exec.Cmd) error   { return runProbe(ctx, cmd) }
func ConfigureProcess(cmd *exec.Cmd) error                { return configureProcess(cmd) }
func TerminateProcess(cmd *exec.Cmd)                      { terminateProcess(cmd) }
func WatchCancel(ctx context.Context, stop func()) func() { return watchCancel(ctx, stop) }
func StreamFailure(ctxErr, groupErr, streamErr, waitErr error) error {
	return streamFailure(ctxErr, groupErr, streamErr, waitErr)
}
func WaitFailure(err error) error           { return waitFailure(err) }
func ConfirmedStreamFailure(err error) bool { return confirmedStreamFailure(err) }
func ConvergeProcessGroup(cmd *exec.Cmd, id proc.Identity, recorded bool) error {
	return convergeProcessGroup(cmd, id, recorded)
}
func NewProcessTracker(cmd *exec.Cmd, id proc.Identity, owned bool, gate *Bridge) *ProcessTracker {
	return newProcessTracker(cmd, id, owned, gate)
}
func UnblockPipeRead(pipeR *os.File) { unblockPipeRead(pipeR) }
func VerifyPipeClosed(pipeR *os.File, wait time.Duration) bool {
	return probePipeEOF(pipeR, wait) == pipeEOFClosed
}
func InspectOwnership(pid int, executable string) (proc.Identity, bool, error) {
	return inspectOwnership(pid, executable)
}
func SuspiciousToolAction(line []byte) bool         { return suspiciousToolAction(line) }
func InodeIdentity(info os.FileInfo) string         { return inodeIdentity(info) }
func ScanProjectHardlinks(root string) HardlinkScan { return scanProjectHardlinks(root) }
func GateHardlinkScan(sb *sandbox.Native, extraRoots ...string) HardlinkScan {
	return gateHardlinkScan(sb, extraRoots...)
}
func ApplyGateHardlinkPolicy(gate *Bridge, approver *NativeApprover, sb *sandbox.Native, scan HardlinkScan) error {
	return applyGateHardlinkPolicy(gate, approver, sb, scan)
}
func (h HardlinkScan) Unknown() bool       { return h.unknown }
func (h HardlinkScan) Dangerous() []string { return h.dangerous }

func ManagedNativeSession(req contract.Request) bool { return managedNativeSession(req) }
func AcquireManagedSessionLock(ctx context.Context, sessionKey, executor string) (func(), error) {
	return acquireManagedSessionLock(ctx, sessionKey, executor)
}
func NativeStateRoot(executor string) string    { return nativeStateRoot(executor) }
func NativeToolID(adapter, cliID string) string { return nativeToolID(adapter, cliID) }
func TrimNativeIDPrefix(id string) string       { return trimNativeIDPrefix(id) }
func NativeToolIDMatches(a, b string) bool      { return nativeToolIDMatches(a, b) }

func NativeResultText(raw json.RawMessage) (string, bool) { return nativeResultText(raw) }
func TrimUTF8(value string, limit int) (string, bool)     { return trimUTF8(value, limit) }
func SanitizeNativeTools(executor string, requested []string, root string) (files, web []string) {
	return sanitizeNativeTools(executor, requested, root)
}
func SanitizeExecutionNativeTools(executor string, requested []string, root, mode string) (files, web []string) {
	return sanitizeExecutionNativeTools(executor, requested, root, mode)
}
func NativeToolNames(files, web []string) []string { return nativeToolNames(files, web) }
func ConfigInsideRoot(root, dir string) bool       { return configInsideRoot(root, dir) }
func NativeProxyEnv(proxy, existing string) map[string]string {
	return nativeProxyEnv(proxy, existing)
}
func ShellQuote(value string) string                    { return shellQuote(value) }
func AppendUnique(list []string, value string) []string { return appendUnique(list, value) }

// WithoutNativeFileEffectTools drops native write/command/image tools when an
// OS boundary cannot be verified.
func WithoutNativeFileEffectTools(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		switch name {
		case nativeBash, nativeWrite, nativeEdit, nativeCodexCommand, nativeCodexFile, nativeCodexImage:
			continue
		}
		out = append(out, name)
	}
	return out
}

// WithoutNativeImageTool drops Codex's native view_image tool when per-call
// approval cannot cover it.
func WithoutNativeImageTool(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if name == nativeCodexImage {
			continue
		}
		out = append(out, name)
	}
	return out
}

// Ensure io import stays referenced cleanly.
var _ io.Reader
