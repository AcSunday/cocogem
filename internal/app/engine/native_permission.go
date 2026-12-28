package engine

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	// nativeAuthorizer binds one step's native approval callback. It is the single
	// host path a CLI adapter may use before a native effect.
	//
	// The callback never trusts the adapter's raw resource: it normalizes the target
	// to a real path (or the fixed network token) and asks the live permission
	// service with the exact run/step/attempt/call identity. A decision is bound to
	// that identity; the returned ResourceScope is the only scope native may use.
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
)

func (x *stepRuntime) nativeAuthorizer() func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
	return func(ctx context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		deny := contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny}
		if ctx.Err() != nil {
			return deny, ctx.Err()
		}
		name := strings.TrimSpace(request.Name)
		callID := strings.TrimSpace(request.CallID)
		if name == "" || callID == "" {
			return deny, errors.New("native request lacks a tool name or call identity")
		}
		action := request.Action
		if action == "" {
			action = domperm.ActionForNativeTool(name)
		}
		if !reportNativeAction(name) || (action != "read" && action != "network") {
			x.nonReportAction.Store(true)
		}
		// A read-only turn (Plan-Only or parallel blind pass) never writes or runs
		// commands and never pops an approval card.
		if (x.step.ReadOnly || x.run.Input.PlanOnly || discoveringProject(x.run)) && (action == "write" || action == "execute") {
			return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "read_only_step: this step is analysis-only; file writes and commands are refused"}, nil
		}
		// The step role is an independent hard ceiling.
		if !x.toolAllowedForRole(nativeAccessName(action, name)) {
			return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "this step's role does not permit that operation"}, nil
		}
		scope := x.nativeScope(action, request.Resource, request.Input)
		if managedProject(x.run) && (action == "write" || action == "execute") && !x.scopeInsideProject(scope) {
			return contract.NativePermissionDecision{Scope: contract.NativeScopeDeny, Reason: "managed changes must stay inside the prepared candidate"}, nil
		}
		run := x.snapshotRun()
		// The host, not the adapter, grades the target. A sensitive credential
		// path is never auto-allowed in autonomous mode and never gains a
		// conversation grant; it needs one explicit high-risk approval.
		risk := request.Risk
		if risk == "" && run.EffectiveExecutionMode != domperm.ExecutionFullAccess && pathscope.SensitivePath(scope) {
			risk = "sensitive_path"
		}
		arguments := request.Input
		if len(arguments) == 0 {
			arguments = []byte("null")
		}
		service := x.engine.perms()
		admission := permissionsvc.AccessRequest{
			Run: run, StepID: x.step.ID, Attempt: x.attemptSnapshot().ID,
			CallID: callID, Name: nativeAccessName(action, name), Arguments: arguments, Scope: scope,
			Risk: risk,
		}
		decision, err := service.CheckToolAccess(ctx, admission)
		if err != nil {
			// A revoked boundary is a definite denial, not a transport failure:
			// the CLI gets "deny" so it can continue without an effect and without
			// waiting for a decision that must never be requested.
			if permissionsvc.IsCode(err, "authority_revoked") {
				return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "the permission mode changed after this execution started"}, nil
			}
			return deny, err
		}
		if decision.Allowed {
			// An automatic admission never acknowledges a risk; a risky target only
			// ever runs after a human decision.
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: scope}, nil
		}
		if decision.Settlement != nil {
			// A consumed one-time allowance must not execute a second time. The
			// CLI has not produced an effect yet, so denying is safe and honest.
			return deny, nil
		}
		if decision.Request != nil {
			return x.awaitNativeDecision(ctx, service, *decision.Request, scope)
		}
		if !decision.Requestable {
			return deny, nil
		}
		reason := strings.TrimSpace(request.Reason)
		if len([]rune(reason)) > 500 {
			reason = string([]rune(reason)[:500])
		}
		if reason == "" {
			reason = reasonForTool(name, scope)
		}
		created, err := service.RequestToolPermission(context.WithoutCancel(ctx), permissionsvc.CreatePermissionRequestInput{
			ThreadID: run.ThreadID, WorkspaceID: run.WorkspaceID, RunID: run.ID,
			StepID: x.step.ID, AttemptID: x.attemptSnapshot().ID, MemberID: x.agent.ID, MemberName: x.agent.DisplayName,
			ToolCallID: callID, Origin: domperm.OriginNative, Adapter: request.Adapter,
			Action: action, ToolName: nativeAccessName(action, name), NormalizedResourceScope: scope,
			Arguments: arguments, Reason: reason, Risk: risk,
		})
		if err != nil {
			return deny, err
		}
		if err := x.observeEvent("tool_finished", map[string]any{
			"tool_call_id": callID, "name": name, "origin": domperm.OriginNative,
			"status": "awaiting_permission", "permission_request_id": created.ID,
		}); err != nil {
			return deny, err
		}
		return x.awaitNativeDecision(ctx, service, created, scope)
	}
}

// awaitNativeDecision suspends only this call until the user decides, then
// consumes a one-time allowance exactly once before authorizing the effect.
func (x *stepRuntime) awaitNativeDecision(ctx context.Context, service *permissionsvc.Service, request domperm.ToolPermissionRequest, scope string) (contract.NativePermissionDecision, error) {
	deny := contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny}
	x.noteAwaitingPermission(request.ToolCallID)
	defer x.clearAwaitingPermission(request.ToolCallID)
	// The callback may run inside a host tool call that owns a pausable
	// execution deadline. Pause it only for the human wait; the adapter executes
	// the approved effect after this returns with the ordinary finite window.
	resume := x.pauseToolDeadline(ctx)
	defer resume()
	decided, err := service.WaitForDecision(ctx, request.ID, permissionWaitInterval)
	if err != nil {
		if ctx.Err() != nil {
			cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = service.CancelPermissionRequest(cancelCtx, request.ID)
			cancel()
		}
		if errors.Is(err, permissionsvc.ErrPermissionExpired) {
			return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "permission mode changed; the request must be re-evaluated"}, nil
		}
		return deny, err
	}
	switch decided.Status {
	case domperm.PermissionAllowedConversation:
		// The adapter is still told to allow exactly this call once; the durable
		// conversation grant is the host's own ledger for later matching calls.
		return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeConversation, ResourceScope: scope,
			AcknowledgedRisk: decided.Risk != ""}, nil
	case domperm.PermissionAllowedOnce:
		run := x.snapshotRun()
		reserved, created, err := service.ConsumeAllowance(ctx, decided.ID, run, x.step.ID, x.attemptSnapshot().ID, request.ToolCallID)
		if err != nil {
			return deny, err
		}
		if !created {
			return deny, nil
		}
		if err := service.MarkAdmissionStarted(context.WithoutCancel(ctx), reserved.ID); err != nil {
			return deny, err
		}
		// The CLI runs the effect after this callback returns, so the admission is
		// settled from that call's terminal event, keyed by its own call id. There
		// is no single shared slot: concurrent native calls each keep their own.
		x.mu.Lock()
		if x.nativeAdmissions == nil {
			x.nativeAdmissions = map[string]string{}
		}
		x.nativeAdmissions[request.ToolCallID] = reserved.ID
		x.mu.Unlock()
		return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: scope,
			AcknowledgedRisk: decided.Risk != ""}, nil
	case domperm.PermissionDenied:
		return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "the user denied this operation"}, nil
	case domperm.PermissionExpired:
		return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "permission mode changed; the request must be re-evaluated"}, nil
	default:
		return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "the request is no longer actionable"}, nil
	}
}

// nativeScope normalizes the adapter's best-effort target. A network effect gets
// the fixed public token; a filesystem/command target resolves against the task
// directory or the bound project, never the process working directory.
func (x *stepRuntime) nativeScope(action, resource string, input []byte) string {
	run := x.snapshotRun()
	if action == "network" || resource == "network:public" || strings.HasPrefix(resource, "external:") {
		if resource != "" {
			return resource
		}
		return "network:public"
	}
	target := strings.TrimSpace(resource)
	if target == "" {
		target = nativeInputPath(input)
	}
	if target == "" {
		target = "."
	}
	if target == "network:public" || strings.HasPrefix(target, "external:") {
		return target
	}
	root := run.ProjectRoot()
	if root == "" {
		root = run.TaskDirectory
	}
	if root == "" {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	return pathscope.NormalizeScope(root, target)
}

// nativeInputPath extracts the most probable target path from a native input
// object. It is only a hint: the resolved scope is what the host approves.
func nativeInputPath(input []byte) string {
	if len(input) == 0 {
		return ""
	}
	var value map[string]any
	if err := json.Unmarshal(input, &value); err != nil {
		return ""
	}
	for _, key := range []string{"file_path", "path", "filePath", "notebook_path", "cmd", "command", "argv", "url"} {
		raw, ok := value[key]
		if !ok {
			continue
		}
		switch typed := raw.(type) {
		case string:
			if strings.TrimSpace(typed) != "" {
				if key == "cmd" || key == "command" {
					// A shell command is not a path. Its working directory is the
					// only scope the host can normalize honestly.
					return ""
				}
				return typed
			}
		case []any:
			if len(typed) > 0 {
				if first, ok := typed[0].(string); ok {
					return first
				}
			}
		}
	}
	return ""
}

// nativeAccessName maps a native tool to the host action vocabulary used by
// CheckToolAccess, so mode/task/grant checks stay identical to host tools.
func nativeAccessName(action, _ string) string {
	switch action {
	case "read":
		return "read_file"
	case "write":
		return "write_file"
	case "run_test":
		return "run_test"
	case "execute":
		return "run_command"
	case "network":
		return "fetch_url"
	case "publish_artifact":
		return "publish_artifact"
	default:
		return "read_file"
	}
}

// snapshotRun re-reads the live run so the callback never authorizes against a
// stale in-memory copy (status, epoch and task revision can change meanwhile).
func (x *stepRuntime) snapshotRun() domexec.Run {
	run := x.run
	if x.engine == nil || x.engine.Store == nil {
		return run
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(x.baseContext()), 3*time.Second)
	defer cancel()
	if err := x.engine.Store.Read(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(x.run.ID)
		if err == nil {
			run = current
		}
		return err
	}); err != nil {
		// Keep the frozen snapshot; CheckToolAccess still compares the live epoch.
		return x.run
	}
	return run
}

// bindNativeAuthorizer attaches the callback to the request. Adapters receive nil
// when this step must not admit any native effect.
func (x *stepRuntime) bindNativeAuthorizer(request *contract.Request) {
	if request == nil {
		return
	}
	request.AuthorizeNative = x.nativeAuthorizer()
}

// settleNativeAdmission settles the one-time allowance consumed by one native
// call from that call's own terminal event. An unknown/interrupted call stays
// unknown so it is never replayed as success.
func (x *stepRuntime) settleNativeAdmission(callID, status string) {
	if callID == "" {
		return
	}
	x.mu.Lock()
	id := ""
	if x.nativeAdmissions != nil {
		id = x.nativeAdmissions[callID]
		delete(x.nativeAdmissions, callID)
	}
	x.mu.Unlock()
	if id == "" {
		return
	}
	settled := domperm.AdmissionCompleted
	switch status {
	case "denied", "canceled":
		settled = domperm.AdmissionFailed
	case "failed", "error":
		settled = domperm.AdmissionFailed
	case "unknown":
		settled = domperm.AdmissionUnknown
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(x.baseContext()), 5*time.Second)
	defer cancel()
	_ = x.engine.perms().SettleAdmission(ctx, id, settled, status)
}
