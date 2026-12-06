package sqlite

import (
	"context"
	"slices"

	"github.com/AcSunday/cocogem/internal/domain/permission"
)

// SavePermissionRequest upserts one request.
func (t *Tx) SavePermissionRequest(v permission.ToolPermissionRequest) error {
	return t.exec(`INSERT INTO tool_permission_requests(id,thread_id,workspace_id,run_id,step_id,attempt_id,member_id,tool_call_id,action,tool_name,normalized_scope,arguments_digest,pre_approval,status,permission_epoch,created_at,revision,body)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET status=excluded.status,revision=excluded.revision,body=excluded.body`,
		v.ID, v.ThreadID, v.WorkspaceID, v.RunID, v.StepID, v.AttemptID, v.MemberID, v.ToolCallID,
		v.Action, v.ToolName, v.NormalizedResourceScope, v.ArgumentsDigest, boolInt(v.PreApproval),
		v.Status, v.PermissionEpoch, v.CreatedAt, v.Revision, body(v))
}

// PermissionRequest reads one request by identity.
func (t *Tx) PermissionRequest(reqID string) (permission.ToolPermissionRequest, error) {
	return get[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE id=?", reqID)
}

// ThreadPermissionRequests lists a thread's pending requests first, then settled history.
func (t *Tx) ThreadPermissionRequests(threadID string, limit int) ([]permission.ToolPermissionRequest, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	pending, err := list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE thread_id=? AND status='pending' ORDER BY created_at,id", threadID)
	if err != nil {
		return nil, err
	}
	settled, err := list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE thread_id=? AND status<>'pending' ORDER BY created_at DESC,id DESC LIMIT ?", threadID, limit)
	if err != nil {
		return nil, err
	}
	slices.Reverse(settled)
	return append(pending, settled...), nil
}

// RunPendingPermissionRequests lists one run's unsettled requests.
func (t *Tx) RunPendingPermissionRequests(runID string) ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE run_id=? AND status='pending' ORDER BY created_at,id", runID)
}

// AllPendingPermissionRequests lists every pending permission request across all threads.
func (t *Tx) AllPendingPermissionRequests() ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE status='pending' ORDER BY created_at,id")
}

// PermissionRequestsByInvocation finds requests bound to one exact call identity.
func (t *Tx) PermissionRequestsByInvocation(runID, stepID, attemptID, toolCallID string) ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE run_id=? AND step_id=? AND attempt_id=? AND tool_call_id=? ORDER BY created_at,id", runID, stepID, attemptID, toolCallID)
}

// PermissionRequestsByRunCall lists every request of one run and call id.
func (t *Tx) PermissionRequestsByRunCall(runID, toolCallID string) ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE run_id=? AND tool_call_id=? ORDER BY created_at,id", runID, toolCallID)
}

// PendingPreApprovals lists this invocation's pending request_tool_access approvals.
func (t *Tx) PendingPreApprovals(runID, stepID, attemptID string) ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE run_id=? AND step_id=? AND attempt_id=? AND status='pending' AND pre_approval=1 ORDER BY created_at,id", runID, stepID, attemptID)
}

// AllowedOncePreApprovals finds an approved-but-unconsumed pre-approval for the exact operation.
func (t *Tx) AllowedOncePreApprovals(runID, stepID, attemptID, action, tool, scope, digest string, epoch int) ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, `SELECT body FROM tool_permission_requests
		WHERE run_id=? AND step_id=? AND attempt_id=? AND action=? AND tool_name=? AND normalized_scope=? AND arguments_digest=?
		AND permission_epoch=? AND status='allowed_once' AND pre_approval=1
		ORDER BY created_at,id`, runID, stepID, attemptID, action, tool, scope, digest, epoch)
}

// AdmissionByRequest reads the single admission of a request, if any.
func (t *Tx) AdmissionByRequest(requestID string) (permission.ToolInvocationAdmission, error) {
	return get[permission.ToolInvocationAdmission](t, "SELECT body FROM tool_invocation_admissions WHERE permission_request_id=?", requestID)
}

// ExpirePendingRequests settles every pending request of another epoch.
func (t *Tx) ExpirePendingRequests(now string, epoch int) error {
	rows, err := list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE status='pending' AND permission_epoch<>?", epoch)
	if err != nil {
		return err
	}
	for _, request := range rows {
		request.Status, request.ResolvedAt, request.Revision = permission.PermissionExpired, now, request.Revision+1
		if err := t.SavePermissionRequest(request); err != nil {
			return err
		}
	}
	return nil
}

// SaveConversationGrant stores one thread-scoped grant.
func (t *Tx) SaveConversationGrant(v permission.ConversationGrant) error {
	return t.exec(`INSERT INTO conversation_grants(id,thread_id,action,tool_matcher,normalized_scope,permission_epoch,status,created_at,body)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET status=excluded.status,body=excluded.body`,
		v.ID, v.ThreadID, v.Action, v.ToolMatcher, v.NormalizedResourceScope, v.PermissionEpoch, v.Status, v.CreatedAt, body(v))
}

// ConversationGrant reads one grant by identity.
func (t *Tx) ConversationGrant(grantID string) (permission.ConversationGrant, error) {
	return get[permission.ConversationGrant](t, "SELECT body FROM conversation_grants WHERE id=?", grantID)
}

// ThreadConversationGrants lists a thread's grants, newest first.
func (t *Tx) ThreadConversationGrants(threadID string) ([]permission.ConversationGrant, error) {
	return list[permission.ConversationGrant](t, "SELECT body FROM conversation_grants WHERE thread_id=? ORDER BY created_at DESC,id DESC", threadID)
}

// RevokeConversationGrantsForThread revokes every active grant of a thread.
func (t *Tx) RevokeConversationGrantsForThread(threadID, now string) error {
	rows, err := list[permission.ConversationGrant](t, "SELECT body FROM conversation_grants WHERE thread_id=? AND status='active'", threadID)
	if err != nil {
		return err
	}
	for _, grant := range rows {
		grant.Status, grant.RevokedAt = "revoked", now
		if err := t.SaveConversationGrant(grant); err != nil {
			return err
		}
	}
	return nil
}

// ExpireConversationGrants revokes grants whose epoch is no longer current.
func (t *Tx) ExpireConversationGrants(now string, epoch int) error {
	rows, err := list[permission.ConversationGrant](t, "SELECT body FROM conversation_grants WHERE status='active' AND permission_epoch<>?", epoch)
	if err != nil {
		return err
	}
	for _, grant := range rows {
		grant.Status, grant.RevokedAt = "revoked", now
		if err := t.SaveConversationGrant(grant); err != nil {
			return err
		}
	}
	return nil
}

// SaveAdmission inserts or updates one admission record.
func (t *Tx) SaveAdmission(v permission.ToolInvocationAdmission) error {
	return t.exec(`INSERT INTO tool_invocation_admissions(id,permission_request_id,tool_call_id,run_id,step_id,attempt_id,status,created_at,body)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET status=excluded.status,body=excluded.body`,
		v.ID, v.PermissionRequestID, v.ToolCallID, v.RunID, v.StepID, v.AttemptID, v.Status, v.ReservedAt, body(v))
}

// AdmissionByRequestCall reads the single admission for a request and call.
func (t *Tx) AdmissionByRequestCall(requestID, toolCallID string) (permission.ToolInvocationAdmission, error) {
	return get[permission.ToolInvocationAdmission](t, "SELECT body FROM tool_invocation_admissions WHERE permission_request_id=? AND tool_call_id=?", requestID, toolCallID)
}

// Admission reads one admission by identity.
func (t *Tx) Admission(admissionID string) (permission.ToolInvocationAdmission, error) {
	return get[permission.ToolInvocationAdmission](t, "SELECT body FROM tool_invocation_admissions WHERE id=?", admissionID)
}

// ReserveAdmission consumes a one-time allowance at-most-once.
func (t *Tx) ReserveAdmission(v permission.ToolInvocationAdmission) (bool, error) {
	result, err := t.tx.ExecContext(t.ctx, `INSERT INTO tool_invocation_admissions(id,permission_request_id,tool_call_id,run_id,step_id,attempt_id,status,created_at,body)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(permission_request_id) DO NOTHING`,
		v.ID, v.PermissionRequestID, v.ToolCallID, v.RunID, v.StepID, v.AttemptID, v.Status, v.ReservedAt, body(v))
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

// AdmissionsByRun lists every admission of one run in creation order.
func (t *Tx) AdmissionsByRun(runID string) ([]permission.ToolInvocationAdmission, error) {
	return list[permission.ToolInvocationAdmission](t, "SELECT body FROM tool_invocation_admissions WHERE run_id=? ORDER BY created_at,id", runID)
}

// PendingPreApprovalsOrRequests lists a thread's pending requests.
func (t *Tx) PendingPreApprovalsOrRequests(threadID string) ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE thread_id=? AND status='pending' ORDER BY created_at,id", threadID)
}

// ReadAdmission reads one admission through its own read transaction.
func (s *Store) ReadAdmission(ctx context.Context, admissionID string) (permission.ToolInvocationAdmission, error) {
	var value permission.ToolInvocationAdmission
	err := s.Read(ctx, func(tx *Tx) error {
		v, err := tx.Admission(admissionID)
		value = v
		return err
	})
	return value, err
}

// PendingPermissionRequestsMatching lists pending requests of a thread for one exact operation.
func (t *Tx) PendingPermissionRequestsMatching(threadID, action, tool, scope string, epoch int, excludeID string) ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, `SELECT body FROM tool_permission_requests
		WHERE thread_id=? AND status='pending' AND action=? AND tool_name=? AND normalized_scope=? AND permission_epoch=? AND id<>?
		ORDER BY created_at,id`, threadID, action, tool, scope, epoch, excludeID)
}

// CancelThreadPendingRequests settles a thread's pending permission requests.
func (t *Tx) CancelThreadPendingRequests(threadID, now string) error {
	rows, err := list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE thread_id=? AND status='pending'", threadID)
	if err != nil {
		return err
	}
	for _, request := range rows {
		request.Status, request.ResolvedAt, request.Revision = permission.PermissionCanceled, now, request.Revision+1
		if err := t.SavePermissionRequest(request); err != nil {
			return err
		}
	}
	return nil
}
