// Command contract regenerates the OpenAPI contract exclusively from internal/httpapi/dto.
package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"

	"github.com/AcSunday/cocogem/internal/httpapi/dto"
)

func schema(t reflect.Type) map[string]any {
	if t == reflect.TypeFor[json.RawMessage]() {
		return map[string]any{}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return map[string]any{"anyOf": []any{schema(t.Elem()), map[string]any{"type": "null"}}}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice:
		return map[string]any{"type": []string{"array", "null"}, "items": schema(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": []string{"object", "null"}, "additionalProperties": schema(t.Elem())}
	case reflect.Struct:
		properties := map[string]any{}
		required := []string{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			parts := strings.Split(f.Tag.Get("json"), ",")
			if parts[0] == "" || parts[0] == "-" {
				continue
			}
			properties[parts[0]] = schema(f.Type)
			if len(parts) == 1 {
				required = append(required, parts[0])
			}
		}
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	return map[string]any{}
}

func ref(name string) map[string]any { return map[string]any{"$ref": "#/components/schemas/" + name} }

func main() {
	schemas := map[string]any{}
	for _, value := range []any{
		dto.Workspace{}, dto.Agent{}, dto.WorkspaceMember{}, dto.Settings{},
		dto.PRDeliveryPolicy{}, dto.PRDeliveryPolicyOverride{}, dto.StructuredDelivery{},
		dto.TaskPRDraft{}, dto.TaskPRState{}, dto.Thread{}, dto.Notification{}, dto.NotificationTarget{}, dto.NotificationList{}, dto.NotificationInput{}, dto.ThreadUnreadInput{}, dto.UnreadCountReply{}, dto.RunInput{}, dto.Run{},
		dto.Delivery{}, dto.Step{}, dto.Attempt{}, dto.ProcessRef{}, dto.Message{},
		dto.Source{}, dto.SourceImport{}, dto.Artifact{}, dto.Event{}, dto.Finding{},
		dto.ArtifactRef{}, dto.ArtifactFile{}, dto.Info{}, dto.SystemInfo{}, dto.ThreadView{},
		dto.RunView{}, dto.RetryInput{}, dto.WorkspaceInput{}, dto.SettingsInput{},
		dto.Trajectory{}, dto.TraceStep{}, dto.TraceAttempt{}, dto.TraceUsage{}, dto.AttemptInput{}, dto.DispatchReceipt{}, dto.SkillReadReceipt{}, dto.Outcome{}, dto.EvidenceRef{},
		dto.MemoryEntry{}, dto.MemoryProposal{}, dto.MemoryDecision{}, dto.MemoryCorrection{}, dto.MemoryLearningSettings{}, dto.MemoryPage{}, dto.MemoryUse{}, dto.MemoryUses{},
		dto.LearningEntry{}, dto.LearningStatus{}, dto.LearningFileDiagnostic{}, dto.LearningOverview{},
		dto.LearningSettings{}, dto.EmbeddingConfig{}, dto.LearningSettingsPatch{}, dto.EmbeddingConfigPatch{},
		dto.CreateLearningEntryInput{}, dto.UpdateLearningEntryInput{}, dto.RevokeLearningEntryInput{},
		dto.EmbeddingTestInput{}, dto.EmbeddingTestReply{}, dto.LearningRebuildReply{},
		dto.ChatReceipt{}, dto.RecallAttribution{}, dto.ThreadLearningView{},
		dto.GlobalSkillItem{}, dto.CustomGlobalSkill{}, dto.GlobalSkillsOverview{}, dto.SaveGlobalSkillInput{}, dto.OpenDirReply{},
		dto.ReflectionPayload{}, dto.ReflectionJob{}, dto.ManualReflectionInput{}, dto.ReflectionJobList{}, dto.ReflectionEnqueueReply{},
		dto.EvalGraderSpec{}, dto.EvalCase{}, dto.EvalSuite{}, dto.EvalCheck{}, dto.EvalAssignment{}, dto.EvalBatch{}, dto.EvalCaseComparison{}, dto.EvalBatchComparison{},
		dto.EvalCreateSuiteInput{}, dto.EvalAddCaseInput{}, dto.EvalStartBatchInput{}, dto.EvalSuiteList{}, dto.EvalBatchList{},
		dto.TaskPRPushInput{}, dto.RetryDeliveryInput{}, dto.DeliveryFeedbackInput{}, dto.ThreadUpdate{}, dto.AuthStatus{}, dto.PasswordInput{},
		dto.SessionReply{}, dto.FeedbackInput{}, dto.VerifyReply{}, dto.VerifyInput{},
		dto.ExecutorInfo{}, dto.DeleteReply{}, dto.TrashItem{}, dto.TrashList{},
		dto.DirectoryListing{}, dto.StudioSnapshot{}, dto.StudioThread{},
		dto.StudioAgentActivity{}, dto.StudioRelay{}, dto.StudioPermission{}, dto.StudioArtifact{},
		dto.Routing{}, dto.MessageContentPage{}, dto.EventPage{}, dto.BudgetPolicy{},
		dto.RuntimePolicy{}, dto.BudgetSources{}, dto.BudgetAccount{}, dto.AcceptanceCriterion{},
		dto.TaskRevision{}, dto.Task{}, dto.CriterionResult{}, dto.CompletionDelivery{}, dto.DeliveryTarget{}, dto.DeliveryAutomation{}, dto.DeliveryAutomationPolicy{}, dto.RepositoryGrant{}, dto.ChangeAssessment{},
		dto.CompletionRecord{}, dto.ToolPermissionRequest{}, dto.ConversationGrant{},
		dto.ToolInvocationAdmission{}, dto.TaskDeliveries{}, dto.UpdateTaskPRDraftInput{},
		dto.PermissionRequestList{}, dto.ConversationGrantList{}, dto.PermissionDecisionInput{},
		dto.SettingsPatch{}, dto.WorkspaceExecution{}, dto.InboxItem{}, dto.Question{},
		dto.TaskProgress{}, dto.TaskMilestone{}, dto.TaskProgressAction{}, dto.TaskChildProgress{}, dto.TaskResult{}, dto.TaskIssue{}, dto.IssueEvidence{},
		dto.TaskView{}, dto.Overview{}, dto.TaskBoardMember{}, dto.TaskBoard{}, dto.TaskDeletion{},
		dto.UsageTotals{}, dto.UsageBucket{}, dto.UsageBreakdown{}, dto.UsageTarget{},
		dto.UsageEntry{}, dto.UsageReport{}, dto.CreateTaskInput{}, dto.RecordCompletionInput{},
		dto.SubmitInboxInput{}, dto.TaskList{}, dto.TaskActionInput{}, dto.TaskBudgetInput{},
		dto.TaskDeleteInput{}, dto.QuestionList{}, dto.QuestionAnswerInput{}, dto.CandidateList{},
		dto.CandidateDiffReply{}, dto.CandidateBranchReply{}, dto.ThreadFileView{},
		dto.CandidateVerification{}, dto.BootstrapInput{}, dto.BootstrapReply{},
	} {
		t := reflect.TypeOf(value)
		schemas[t.Name()] = schema(t)
	}
	schemas["ModelOptions"] = schema(reflect.TypeFor[dto.ModelOptions]())
	schemas["ModelOptions"].(map[string]any)["properties"].(map[string]any)["thinking_levels"].(map[string]any)["type"] = "array"
	schemas["PasswordInput"].(map[string]any)["properties"].(map[string]any)["password"] = map[string]any{"type": "string", "minLength": 12, "maxLength": 128, "writeOnly": true}
	schemas["Event"].(map[string]any)["description"] = "Persisted per-run event. seq is strictly increasing; clients deduplicate (run_id,seq)."
	props := func(name string) map[string]any { return schemas[name].(map[string]any)["properties"].(map[string]any) }
	props("MessageContentPage")["message"] = ref("Message")
	for name, field := range map[string]string{"TaskBoard": "tasks", "TaskList": "items", "Overview": "tasks"} {
		props(name)[field].(map[string]any)["items"] = ref("TaskView")
	}
	props("TaskView")["progress"] = ref("TaskProgress")
	props("TaskProgress")["phase"].(map[string]any)["enum"] = []string{
		"needs_answer", "needs_retry", "needs_revalidation", "running", "not_started", "paused", "waiting_budget",
		"waiting_resource", "waiting_other", "verification", "delivering", "delivery_issue", "review", "completed", "canceled",
	}
	props("TaskProgress")["action"] = ref("TaskProgressAction")
	props("TaskProgress")["milestones"].(map[string]any)["items"] = ref("TaskMilestone")
	props("TaskMilestone")["kind"].(map[string]any)["enum"] = []string{"started", "handoff", "parallel", "returned", "reviewed", "delivered", "accepted"}
	props("TaskProgressAction")["kind"].(map[string]any)["enum"] = []string{
		"authorize", "answer", "retry", "revalidate", "open_execution", "start", "resume", "budget", "wait", "review", "view",
	}
	props("TaskProgress")["results"].(map[string]any)["items"] = ref("TaskResult")
	props("TaskProgress")["issues"].(map[string]any)["items"] = ref("TaskIssue")
	props("TaskProgress")["children"] = ref("TaskChildProgress")
	props("TaskIssue")["status"].(map[string]any)["enum"] = []string{"open", "retest", "resolved", "previous"}
	props("TaskIssue")["evidence"].(map[string]any)["items"] = ref("IssueEvidence")
	props("LearningOverview")["status"] = ref("LearningStatus")
	props("LearningOverview")["recent"] = map[string]any{"type": "array", "items": ref("LearningEntry")}
	props("LearningOverview")["habits"] = map[string]any{"type": "array", "items": ref("LearningEntry")}
	props("LearningOverview")["facts"] = map[string]any{"type": "array", "items": ref("LearningEntry")}
	props("LearningOverview")["superseded"] = map[string]any{"type": "array", "items": ref("LearningEntry")}
	props("LearningStatus")["parse_errors"] = map[string]any{"type": "array", "items": ref("LearningFileDiagnostic")}
	props("LearningRebuildReply")["parse_errors"] = map[string]any{"type": "array", "items": ref("LearningFileDiagnostic")}
	props("LearningSettings")["embedding"] = ref("EmbeddingConfig")
	props("LearningSettingsPatch")["embedding"] = map[string]any{"anyOf": []any{ref("EmbeddingConfigPatch"), map[string]any{"type": "null"}}}
	props("ThreadLearningView")["receipts"] = map[string]any{"type": "array", "items": ref("ChatReceipt")}
	props("ThreadLearningView")["citations"] = map[string]any{"type": "array", "items": ref("RecallAttribution")}
	props("GlobalSkillsOverview")["skills"] = map[string]any{"type": "array", "items": ref("GlobalSkillItem")}
	props("GlobalSkillsOverview")["custom_skills"] = map[string]any{"type": "array", "items": ref("CustomGlobalSkill")}
	props("MemoryPage")["items"] = map[string]any{"type": "array", "items": ref("MemoryEntry")}
	props("MemoryUses")["items"] = map[string]any{"type": "array", "items": ref("MemoryUse")}
	props("ReflectionJobList")["items"] = map[string]any{"type": "array", "items": ref("ReflectionJob")}
	props("ReflectionEnqueueReply")["job"] = ref("ReflectionJob")
	props("ReflectionJob")["payload"] = ref("ReflectionPayload")
	props("EvalSuiteList")["items"] = map[string]any{"type": "array", "items": ref("EvalSuite")}
	props("EvalSuite")["cases"] = map[string]any{"type": "array", "items": ref("EvalCase")}
	props("EvalCase")["grader"] = ref("EvalGraderSpec")
	props("EvalAddCaseInput")["grader"] = ref("EvalGraderSpec")
	props("EvalBatchList")["items"] = map[string]any{"type": "array", "items": ref("EvalBatch")}
	props("EvalBatch")["assignments"] = map[string]any{"type": "array", "items": ref("EvalAssignment")}
	props("EvalAssignment")["checks"] = map[string]any{"type": "array", "items": ref("EvalCheck")}
	props("EvalBatchComparison")["per_case"] = map[string]any{"type": "array", "items": ref("EvalCaseComparison")}
	props("MemoryDecision")["action"].(map[string]any)["enum"] = []string{"approve", "defer", "reject", "revoke", "suspend", "resume", "correct", "forget"}
	props("MemoryDecision")["correction"] = ref("MemoryCorrection")
	props("MemoryDecision")["confirm_forget"].(map[string]any)["description"] = "Required and true only for permanent erasure of all revisions."
	props("MemoryCorrection")["topic"].(map[string]any)["maxLength"] = 120
	props("MemoryCorrection")["body"].(map[string]any)["maxLength"] = 4000
	props("MemoryCorrection")["applies_when"].(map[string]any)["maxLength"] = 500
	props("MemoryDecision")["revision"].(map[string]any)["minimum"] = 1
	props("MemoryDecision")["reason"].(map[string]any)["maxLength"] = 500
	for _, input := range []string{"MemoryProposal", "MemoryDecision"} {
		props(input)["request_id"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 200}
	}
	for name, description := range map[string]string{
		"id":           "Accepted for compatibility; ignored. The path id is authoritative.",
		"workspace_id": "Accepted for compatibility; ignored. A thread never changes workspace.",
		"revision":     "Accepted for compatibility; ignored. If-Match is authoritative.",
		"updated_at":   "Accepted for compatibility; ignored. The server sets the timestamp.",
	} {
		props("ThreadUpdate")[name].(map[string]any)["description"] = description
	}
	props("DirectoryListing")["items"].(map[string]any)["type"] = "array"
	for _, name := range []string{"models", "roots", "verified", "limits"} {
		p := props("SystemInfo")[name].(map[string]any)
		if name == "models" || name == "roots" {
			p["type"] = "array"
		} else {
			p["type"] = "object"
		}
	}
	for _, name := range []string{"runs", "sources"} {
		props("ThreadView")[name].(map[string]any)["type"] = "array"
	}
	props("TaskDeleteInput")["task_ids"].(map[string]any)["minItems"] = 1
	props("TaskDeleteInput")["task_ids"].(map[string]any)["maxItems"] = 200
	for _, name := range []string{"message_ids", "artifact_refs"} {
		props("Delivery")[name].(map[string]any)["type"] = "array"
	}
	var normalizeDelivery func(any)
	normalizeDelivery = func(value any) {
		switch node := value.(type) {
		case map[string]any:
			if _, ok := node["delivery"]; ok {
				node["delivery"] = map[string]any{"anyOf": []any{ref("Delivery"), map[string]any{"type": "null"}}, "description": "Authoritative final message and exact artifact version references, recorded atomically on success. Null on legacy history that never recorded a delivery; never inferred from timestamps."}
			}
			for _, child := range node {
				normalizeDelivery(child)
			}
		case []any:
			for _, child := range node {
				normalizeDelivery(child)
			}
		}
	}
	for _, value := range schemas {
		normalizeDelivery(value)
	}
	props("NotificationTarget")["type"].(map[string]any)["enum"] = []string{"conversation", "task", "question", "permission"}
	props("Notification")["target"] = map[string]any{"anyOf": []any{ref("NotificationTarget"), map[string]any{"type": "null"}}}
	props("NotificationList")["items"] = map[string]any{"type": "array", "items": ref("Notification")}
	props("ThreadView")["messages"].(map[string]any)["properties"].(map[string]any)["items"].(map[string]any)["type"] = "array"
	props("EventPage")["items"].(map[string]any)["type"] = "array"
	for _, name := range []string{"threads", "agents", "relays", "pending_permissions", "artifacts"} {
		props("StudioSnapshot")[name].(map[string]any)["type"] = "array"
	}
	for _, name := range []string{"series", "by_model", "by_executor", "by_agent", "by_workspace", "top_targets", "recent", "executors"} {
		props("UsageReport")[name].(map[string]any)["type"] = "array"
	}
	for _, name := range []string{"workspaces", "members"} {
		props("UsageReport")[name].(map[string]any)["type"] = "object"
	}
	schemas["Error"] = map[string]any{"type": "object", "required": []string{"error"}, "properties": map[string]any{"error": map[string]any{"type": "object", "required": []string{"code", "message", "request_id", "details"}, "properties": map[string]any{"code": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"}, "request_id": map[string]any{"type": "string"}, "details": map[string]any{"type": "object"}}}}}
	paths := map[string]any{}
	add := func(path, method, name, response string, request string) {
		item, ok := paths[path].(map[string]any)
		if !ok {
			item = map[string]any{}
			paths[path] = item
		}
		op := map[string]any{"operationId": name, "responses": map[string]any{"200": map[string]any{"description": "Success", "content": map[string]any{"application/json": map[string]any{"schema": ref(response)}}}, "default": map[string]any{"description": "Structured error", "content": map[string]any{"application/json": map[string]any{"schema": ref("Error")}}}}}
		params := []any{}
		for _, part := range strings.Split(path, "/") {
			if strings.HasPrefix(part, "{") {
				params = append(params, map[string]any{"in": "path", "name": strings.Trim(part, "{}"), "required": true, "schema": map[string]any{"type": "string"}})
			}
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if request != "" {
			op["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": ref(request)}}}
		}
		item[method] = op
	}
	lists := map[string]string{"WorkspaceList": "Workspace", "AgentList": "Agent", "ThreadList": "Thread", "ArtifactList": "Artifact"}
	for name, item := range lists {
		schemas[name] = map[string]any{"type": "object", "required": []string{"items"}, "properties": map[string]any{"items": map[string]any{"type": []string{"array", "null"}, "items": ref(item)}, "next_cursor": map[string]any{"type": "string"}}, "additionalProperties": false}
	}
	schemas["EmptyInput"] = map[string]any{"type": "object", "additionalProperties": false}
	schemas["RunRequest"] = schema(reflect.TypeFor[dto.RunInput]())
	schemas["RunRequest"].(map[string]any)["required"] = []string{"message"}
	for _, properties := range []map[string]any{
		props("RunInput"), props("RunRequest"),
		props("Run")["input"].(map[string]any)["properties"].(map[string]any),
	} {
		properties["research_scope"].(map[string]any)["description"] = "auto: research proactively with granted tools as needed, including URLs in the message; given_sources: supplied URLs, bound files and captured sources only; web_discovery: explicitly require online search. Empty retains legacy given-source behavior."
	}
	schemas["WorkspaceInput"].(map[string]any)["required"] = []string{"name"}
	schemas["AgentInput"] = schema(reflect.TypeFor[dto.Agent]())
	schemas["AgentInput"].(map[string]any)["required"] = []string{"display_name", "handle", "model"}
	schemas["WorkspaceMemberInput"] = schema(reflect.TypeFor[dto.WorkspaceMember]())
	schemas["WorkspaceMemberInput"].(map[string]any)["required"] = []string{"enabled"}
	schemas["ThreadInput"] = schema(reflect.TypeFor[dto.Thread]())
	schemas["ThreadInput"].(map[string]any)["required"] = []string{"title"}
	for _, endpoint := range [][5]string{
		{"/api/v1/learning/overview", "get", "learningOverview", "LearningOverview", ""},
		{"/api/v1/learning/entries", "post", "createLearningEntry", "LearningEntry", "CreateLearningEntryInput"},
		{"/api/v1/learning/entries/{id}", "patch", "updateLearningEntry", "LearningEntry", "UpdateLearningEntryInput"},
		{"/api/v1/learning/entries/{id}/revoke", "post", "revokeLearningEntry", "LearningEntry", "RevokeLearningEntryInput"},
		{"/api/v1/learning/entries/{id}/restore", "post", "restoreLearningEntry", "LearningEntry", "EmptyInput"},
		{"/api/v1/learning/settings", "get", "getLearningSettings", "LearningSettings", ""},
		{"/api/v1/learning/settings", "patch", "patchLearningSettings", "LearningSettings", "LearningSettingsPatch"},
		{"/api/v1/learning/embedding/test", "post", "testLearningEmbedding", "EmbeddingTestReply", "EmbeddingTestInput"},
		{"/api/v1/learning/rebuild", "post", "rebuildLearningIndex", "LearningRebuildReply", "EmptyInput"},
		{"/api/v1/threads/{id}/learning", "get", "threadLearning", "ThreadLearningView", ""},
		{"/api/v1/skills/global", "get", "getGlobalSkills", "GlobalSkillsOverview", ""},
		{"/api/v1/skills/global/{id}", "put", "saveGlobalSkill", "GlobalSkillsOverview", "SaveGlobalSkillInput"},
		{"/api/v1/skills/global/{id}", "delete", "deleteCustomGlobalSkill", "GlobalSkillsOverview", ""},
		{"/api/v1/skills/global/{id}/apply-official", "post", "applyOfficialGlobalSkill", "GlobalSkillsOverview", "EmptyInput"},
		{"/api/v1/skills/global/{id}/ignore-update", "post", "ignoreOfficialGlobalSkillUpdate", "GlobalSkillsOverview", "EmptyInput"},
		{"/api/v1/skills/global/{id}/restore-backup", "post", "restoreGlobalSkillBackup", "GlobalSkillsOverview", "EmptyInput"},
		{"/api/v1/skills/global/open-dir", "post", "openGlobalSkillsDir", "OpenDirReply", "EmptyInput"},
		{"/api/v1/runs/{id}/learning", "get", "runTrajectory", "Trajectory", ""},
		{"/api/v1/workspaces/{id}/learning-settings", "get", "getWorkspaceLearningSettings", "MemoryLearningSettings", ""},
		{"/api/v1/workspaces/{id}/learning-settings", "patch", "patchWorkspaceLearningSettings", "MemoryLearningSettings", "MemoryLearningSettings"},
		{"/api/v1/workspaces/{id}/memories", "get", "listWorkspaceMemories", "MemoryPage", ""},
		{"/api/v1/workspaces/{id}/memories", "post", "proposeWorkspaceMemory", "MemoryEntry", "MemoryProposal"},
		{"/api/v1/me/memories", "get", "listPersonalMemories", "MemoryPage", ""},
		{"/api/v1/me/memories", "post", "proposePersonalMemory", "MemoryEntry", "MemoryProposal"},
		{"/api/v1/memories/{id}/revisions", "get", "memoryHistory", "MemoryPage", ""},
		{"/api/v1/memories/{id}/decisions", "post", "decideMemory", "MemoryEntry", "MemoryDecision"},
		{"/api/v1/runs/{id}/memories", "get", "runMemories", "MemoryUses", ""},
		{"/api/v1/workspaces/{id}/reflections", "get", "listWorkspaceReflections", "ReflectionJobList", ""},
		{"/api/v1/workspaces/{id}/reflections", "post", "enqueueWorkspaceReflection", "ReflectionEnqueueReply", "ManualReflectionInput"},
		{"/api/v1/workspaces/{id}/eval/suites", "get", "listEvalSuites", "EvalSuiteList", ""},
		{"/api/v1/workspaces/{id}/eval/suites", "post", "createEvalSuite", "EvalSuite", "EvalCreateSuiteInput"},
		{"/api/v1/eval/suites/{id}/cases", "post", "addEvalCase", "EvalSuite", "EvalAddCaseInput"},
		{"/api/v1/workspaces/{id}/eval/batches", "get", "listEvalBatches", "EvalBatchList", ""},
		{"/api/v1/workspaces/{id}/eval/batches", "post", "startEvalBatch", "EvalBatch", "EvalStartBatchInput"},
		{"/api/v1/eval/batches/{id}", "get", "getEvalBatch", "EvalBatch", ""},
		{"/api/v1/eval/batches/{id}/cancel", "post", "cancelEvalBatch", "EvalBatch", ""},
		{"/api/v1/eval/compare", "get", "compareEvalBatches", "EvalBatchComparison", ""},
		{"/api/v1/system/model-options", "get", "modelOptions", "ModelOptions", ""},
		{"/api/v1/directories", "get", "directories", "DirectoryListing", ""}, {"/api/v1/bootstrap", "post", "bootstrap", "BootstrapReply", "BootstrapInput"},
		{"/auth/status", "get", "authStatus", "AuthStatus", ""}, {"/auth/setup", "post", "setupPassword", "SessionReply", "PasswordInput"}, {"/auth/login", "post", "login", "SessionReply", "PasswordInput"}, {"/api/v1/auth/logout", "post", "logout", "AuthStatus", "EmptyInput"}, {"/api/v1/system", "get", "system", "SystemInfo", ""}, {"/api/v1/system/verify", "post", "verify", "VerifyReply", "VerifyInput"},
		{"/api/v1/workspaces", "get", "workspaces", "WorkspaceList", ""}, {"/api/v1/workspaces", "post", "createWorkspace", "Workspace", "WorkspaceInput"}, {"/api/v1/workspaces/{id}", "patch", "updateWorkspace", "Workspace", "WorkspaceInput"}, {"/api/v1/workspaces/{id}", "delete", "deleteWorkspace", "DeleteReply", ""},
		{"/api/v1/workspaces/{id}/agents", "get", "agents", "AgentList", ""}, {"/api/v1/agents/{id}", "patch", "updateAgent", "Agent", "AgentInput"}, {"/api/v1/agents/{id}", "delete", "deleteAgent", "DeleteReply", ""},
		{"/api/v1/agents", "get", "globalAgents", "AgentList", ""}, {"/api/v1/agents", "post", "createGlobalAgent", "Agent", "AgentInput"},
		{"/api/v1/settings", "get", "settings", "Settings", ""}, {"/api/v1/settings", "patch", "updateSettings", "Settings", "SettingsInput"},
		{"/api/v1/workspaces/{id}/members/{agentID}", "put", "linkMember", "Agent", "WorkspaceMemberInput"}, {"/api/v1/workspaces/{id}/members/{agentID}", "patch", "updateMember", "Agent", "WorkspaceMemberInput"}, {"/api/v1/workspaces/{id}/members/{agentID}", "delete", "unlinkMember", "DeleteReply", ""},
		{"/api/v1/workspaces/{id}/threads", "get", "threads", "ThreadList", ""}, {"/api/v1/workspaces/{id}/threads", "post", "createThread", "Thread", "ThreadInput"}, {"/api/v1/threads/{id}", "get", "thread", "ThreadView", ""}, {"/api/v1/threads/{id}", "patch", "updateThread", "Thread", "ThreadUpdate"}, {"/api/v1/threads/{id}/unread", "put", "setThreadUnread", "Thread", "ThreadUnreadInput"}, {"/api/v1/threads/{id}", "delete", "deleteThread", "DeleteReply", ""},
		{"/api/v1/notifications", "get", "listNotifications", "NotificationList", ""}, {"/api/v1/notifications", "post", "createNotification", "Notification", "NotificationInput"}, {"/api/v1/notifications/{id}/read", "post", "markNotificationRead", "Notification", "EmptyInput"}, {"/api/v1/notifications/read-all", "post", "markAllNotificationsRead", "UnreadCountReply", "EmptyInput"}, {"/api/v1/notifications", "delete", "clearNotifications", "UnreadCountReply", ""},
		{"/api/v1/trash", "get", "trash", "TrashList", ""}, {"/api/v1/threads/{id}/restore", "post", "restoreThread", "Thread", "EmptyInput"}, {"/api/v1/threads/{id}/permanent", "delete", "permanentDeleteThread", "DeleteReply", ""},
		{"/api/v1/threads/{id}/runs", "post", "submitRun", "Run", "RunRequest"}, {"/api/v1/runs/{id}", "get", "run", "RunView", ""}, {"/api/v1/runs/{id}/cancel", "post", "cancelRun", "Run", "EmptyInput"}, {"/api/v1/runs/{id}/resume", "post", "resumeRun", "Run", "EmptyInput"}, {"/api/v1/runs/{id}/retry", "post", "retryRun", "Run", "RetryInput"},
		{"/api/v1/tasks", "get", "projectTaskBoard", "TaskBoard", ""}, {"/api/v1/usage", "get", "usageReport", "UsageReport", ""}, {"/api/v1/tasks/delete", "post", "deleteProjectTasks", "TaskDeletion", "TaskDeleteInput"}, {"/api/v1/workspaces/{id}/overview", "get", "projectOverview", "Overview", ""}, {"/api/v1/workspaces/{id}/studio", "get", "workspaceStudio", "StudioSnapshot", ""}, {"/api/v1/workspaces/{id}/tasks", "get", "projectTasks", "TaskList", ""}, {"/api/v1/workspaces/{id}/tasks", "post", "createProjectTask", "TaskView", "CreateTaskInput"}, {"/api/v1/tasks/{id}", "get", "projectTask", "TaskView", ""},
		{"/api/v1/tasks/{id}/retry-delivery", "post", "retryDelivery", "CompletionRecord", "RetryDeliveryInput"},
		{"/api/v1/tasks/{id}/delivery-feedback", "post", "checkDelivery", "CompletionRecord", "DeliveryFeedbackInput"},
		{"/api/v1/tasks/{id}/completions", "post", "completeProjectTask", "CompletionRecord", "RecordCompletionInput"}, {"/api/v1/tasks/{id}/pr-draft", "patch", "updateTaskPRDraft", "TaskPRState", "UpdateTaskPRDraftInput"}, {"/api/v1/tasks/{id}/pr/push", "post", "pushTaskPR", "TaskPRState", "TaskPRPushInput"}, {"/api/v1/tasks/{id}/inbox", "post", "submitTaskInbox", "InboxItem", "SubmitInboxInput"},
		{"/api/v1/tasks/{id}/actions", "post", "projectTaskAction", "Task", "TaskActionInput"},
		{"/api/v1/tasks/{id}/start", "post", "startProjectTask", "Run", "EmptyInput"},
		{"/api/v1/tasks/{id}/questions", "get", "taskQuestions", "QuestionList", ""}, {"/api/v1/tasks/{id}/questions/{questionID}/answers", "post", "answerTaskQuestion", "Question", "QuestionAnswerInput"},
		{"/api/v1/threads/{id}/sources", "post", "importSource", "SourceImport", ""}, {"/api/v1/sources/{id}/original", "get", "sourceOriginal", "Source", ""}, {"/api/v1/artifacts/{id}/versions/{version}/files/{sourceID}", "get", "artifactFile", "ArtifactFile", ""},
		{"/api/v1/tasks/{id}/budget", "get", "projectTaskBudget", "BudgetAccount", ""}, {"/api/v1/tasks/{id}/budget", "patch", "adjustProjectTaskBudget", "BudgetAccount", "TaskBudgetInput"},
		{"/api/v1/tasks/{id}/deliveries", "get", "projectTaskDeliveries", "TaskDeliveries", ""},
		{"/api/v1/threads/{id}/permission-requests", "get", "threadPermissionRequests", "PermissionRequestList", ""}, {"/api/v1/permission-requests/{id}/decisions", "post", "decidePermissionRequest", "ToolPermissionRequest", "PermissionDecisionInput"}, {"/api/v1/threads/{id}/permission-grants", "get", "threadPermissionGrants", "ConversationGrantList", ""}, {"/api/v1/permission-grants/{id}/revoke", "post", "revokePermissionGrant", "ConversationGrant", "EmptyInput"},
		{"/api/v1/runs/{id}/events", "get", "runEvents", "Event", ""}, {"/api/v1/runs/{id}/event-history", "get", "runEventHistory", "EventPage", ""}, {"/api/v1/runs/{id}/messages/{messageID}/content", "get", "runMessageContent", "MessageContentPage", ""}, {"/api/v1/sources/{id}", "get", "source", "Source", ""}, {"/api/v1/threads/{id}/file", "get", "threadFile", "ThreadFileView", ""}, {"/api/v1/threads/{id}/artifacts", "get", "artifacts", "ArtifactList", ""}, {"/api/v1/threads/{id}/candidates", "get", "threadCandidates", "CandidateList", ""}, {"/api/v1/threads/{id}/candidates/{executionID}/diff", "get", "candidateDiff", "CandidateDiffReply", ""}, {"/api/v1/threads/{id}/candidates/{executionID}/apply", "post", "applyCandidate", "WorkspaceExecution", "EmptyInput"}, {"/api/v1/threads/{id}/candidates/{executionID}/discard", "post", "discardCandidate", "WorkspaceExecution", "EmptyInput"}, {"/api/v1/threads/{id}/candidates/{executionID}/export-branch", "post", "exportCandidateBranch", "CandidateBranchReply", "EmptyInput"}, {"/api/v1/artifacts/{id}/versions/{version}", "get", "artifact", "Artifact", ""}, {"/api/v1/artifacts/{id}/versions/{version}", "patch", "feedback", "Artifact", "FeedbackInput"}, {"/api/v1/artifacts/{id}/versions/{version}/export", "get", "exportArtifact", "Artifact", ""},
	} {
		add(endpoint[0], endpoint[1], endpoint[2], endpoint[3], endpoint[4])
	}
	for path, raw := range paths {
		for method, rawOperation := range raw.(map[string]any) {
			op := rawOperation.(map[string]any)
			params, _ := op["parameters"].([]any)
			if path == "/api/v1/system/model-options" {
				params = append(params, map[string]any{"in": "query", "name": "executor", "required": true, "schema": map[string]any{"type": "string", "enum": []string{"opencode"}}}, map[string]any{"in": "query", "name": "model", "schema": map[string]any{"type": "string", "maxLength": 150}, "description": "OpenCode provider/model, provider/model#variant, or default. Reads the local catalog without an upstream prompt."})
			}
			if path == "/api/v1/directories" {
				params = append(params, map[string]any{"in": "query", "name": "path", "description": "Existing local directory; empty starts at allowed roots or the home directory. Does not bind a workspace.", "schema": map[string]any{"type": "string", "maxLength": 4096}})
			}
			if path == "/api/v1/usage" {
				params = append(params,
					map[string]any{"in": "query", "name": "range", "schema": map[string]any{"type": "string", "enum": []string{"today", "7d", "30d", "all"}, "default": "7d"}},
					map[string]any{"in": "query", "name": "workspace_id", "schema": map[string]any{"type": "string"}},
					map[string]any{"in": "query", "name": "executor", "schema": map[string]any{"type": "string"}},
					map[string]any{"in": "query", "name": "agent_id", "schema": map[string]any{"type": "string"}},
					map[string]any{"in": "query", "name": "tz_offset", "schema": map[string]any{"type": "integer", "minimum": -840, "maximum": 840}},
				)
			}
			if method != "get" && !strings.HasPrefix(path, "/auth/") {
				params = append(params, map[string]any{"in": "header", "name": "X-CSRF-Token", "required": true, "schema": map[string]any{"type": "string"}})
			}
			if (method == "patch" && path != "/api/v1/workspaces/{id}/learning-settings" && path != "/api/v1/learning/settings" && path != "/api/v1/learning/entries/{id}") || method == "delete" && (strings.Contains(path, "/members/") || strings.HasSuffix(path, "/permanent") || strings.HasPrefix(path, "/api/v1/agents/")) || path == "/api/v1/threads/{id}/restore" || strings.HasSuffix(path, "/answers") && method == "post" {
				params = append(params, map[string]any{"in": "header", "name": "If-Match", "required": true, "schema": map[string]any{"type": "string"}})
			}
			if path == "/api/v1/learning/overview" && method == "get" {
				params = append(params,
					map[string]any{"in": "query", "name": "workspace_id", "schema": map[string]any{"type": "string"}},
					map[string]any{"in": "query", "name": "q", "schema": map[string]any{"type": "string"}},
				)
			}
			if path == "/api/v1/workspaces/{id}/memories" || path == "/api/v1/me/memories" {
				if method == "get" {
					for _, name := range []string{"q", "kind", "status", "member_id", "source_message_id", "cursor"} {
						params = append(params, map[string]any{"in": "query", "name": name, "schema": map[string]any{"type": "string"}})
					}
					params = append(params, map[string]any{"in": "query", "name": "limit", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 30}})
				}
			}
			if path == "/api/v1/workspaces/{id}/reflections" && method == "get" {
				params = append(params, map[string]any{"in": "query", "name": "limit", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 30}})
			}
			if path == "/api/v1/eval/compare" && method == "get" {
				for _, name := range []string{"baseline", "candidate"} {
					params = append(params, map[string]any{"in": "query", "name": name, "required": true, "schema": map[string]any{"type": "string"}})
				}
			}
			if path == "/api/v1/memories/{id}/decisions" && method == "post" {
				params = append(params, map[string]any{"in": "header", "name": "If-Match", "required": true, "schema": map[string]any{"type": "string"}})
			}
			if path == "/api/v1/bootstrap" {
				params = append(params, map[string]any{"in": "header", "name": "Idempotency-Key", "required": true, "schema": map[string]any{"type": "string", "minLength": 16, "maxLength": 100}})
			}
			if (strings.HasSuffix(path, "/runs") || strings.HasSuffix(path, "/resume") || strings.HasSuffix(path, "/retry") || strings.HasSuffix(path, "/start")) && method == "post" {
				if strings.HasSuffix(path, "/runs") {
					params = append(params, map[string]any{"in": "header", "name": "Idempotency-Key", "required": true, "schema": map[string]any{"type": "string", "minLength": 16, "maxLength": 100}})
				}
				if strings.HasSuffix(path, "/retry") {
					params = append(params, map[string]any{"in": "header", "name": "Idempotency-Key", "required": true, "description": "Required when retrying a failed, canceled, or unstarted root step; reuse the same key after a lost response.", "schema": map[string]any{"type": "string", "minLength": 16, "maxLength": 100}})
				}
				responses := op["responses"].(map[string]any)
				responses["202"] = responses["200"]
				delete(responses, "200")
			}
			if method == "get" && (strings.HasSuffix(path, "/threads") || strings.HasPrefix(path, "/api/v1/threads/") && !strings.Contains(strings.TrimPrefix(path, "/api/v1/threads/"), "/")) {
				params = append(params, map[string]any{"in": "query", "name": "cursor", "schema": map[string]any{"type": "string"}}, map[string]any{"in": "query", "name": "limit", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}})
			}
			if path == "/api/v1/notifications" && method == "get" {
				params = append(params, map[string]any{"in": "query", "name": "limit", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 200}})
			}
			if strings.HasSuffix(path, "/events") {
				params = append(params, map[string]any{"in": "query", "name": "after", "schema": map[string]any{"type": "integer", "minimum": 0}}, map[string]any{"in": "header", "name": "Last-Event-ID", "schema": map[string]any{"type": "string"}})
			}
			if strings.HasSuffix(path, "/event-history") {
				params = append(params, map[string]any{"in": "query", "name": "after", "schema": map[string]any{"type": "integer", "minimum": 0, "default": 0}}, map[string]any{"in": "query", "name": "limit", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "default": 100}})
			}
			if strings.HasSuffix(path, "/content") {
				params = append(params, map[string]any{"in": "query", "name": "cursor", "schema": map[string]any{"type": "string"}}, map[string]any{"in": "query", "name": "limit", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 32, "default": 8}})
			}
			if len(params) > 0 {
				op["parameters"] = params
			}
			if strings.HasPrefix(path, "/auth/") {
				op["security"] = []any{}
			}
			if strings.HasSuffix(path, "/sources") && method == "post" {
				responses := op["responses"].(map[string]any)
				responses["201"] = responses["200"]
				delete(responses, "200")
				op["requestBody"] = map[string]any{"required": true, "content": map[string]any{"multipart/form-data": map[string]any{"schema": map[string]any{"type": "object", "required": []string{"file"}, "properties": map[string]any{"file": map[string]any{"type": "string", "format": "binary"}}}}}}
			}
			if strings.Contains(path, "/files/{sourceID}") || strings.HasSuffix(path, "/original") {
				op["responses"].(map[string]any)["200"] = map[string]any{"description": "Immutable file download", "content": map[string]any{"application/octet-stream": map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}}}
			}
			if strings.HasSuffix(path, "/export") {
				op["responses"].(map[string]any)["200"] = map[string]any{"description": "Markdown download", "content": map[string]any{"text/markdown": map[string]any{"schema": map[string]any{"type": "string"}}}}
			}
		}
	}
	stream := paths["/api/v1/runs/{id}/events"].(map[string]any)["get"].(map[string]any)
	stream["responses"].(map[string]any)["200"] = map[string]any{"description": "SSE: each data field is an Event JSON object; id is seq. Heartbeats carry no business sequence.", "content": map[string]any{"text/event-stream": map[string]any{"schema": ref("Event")}}}
	var describeContextSize func(any)
	describeContextSize = func(value any) {
		switch node := value.(type) {
		case map[string]any:
			if properties, ok := node["properties"].(map[string]any); ok {
				if field, ok := properties["context_size"].(map[string]any); ok {
					field["description"] = "Estimated input token budget. Empty or 0 follows the CLI's configured context window; an explicit value must be at least 1024."
				}
			}
			for _, child := range node {
				describeContextSize(child)
			}
		case []any:
			for _, child := range node {
				describeContextSize(child)
			}
		}
	}
	for _, value := range schemas {
		describeContextSize(value)
	}
	doc := map[string]any{"openapi": "3.1.0", "info": map[string]any{"title": "Cocogem local workspace API", "version": "0.1.0"}, "paths": paths, "components": map[string]any{"schemas": schemas, "securitySchemes": map[string]any{"localSession": map[string]any{"type": "apiKey", "in": "cookie", "name": "cocogem_session"}}}, "security": []any{map[string]any{"localSession": []string{}}}}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		panic(err)
	}
	if err := os.MkdirAll("api", 0755); err != nil {
		panic(err)
	}
	if err := os.WriteFile("api/openapi.yaml", append(b, '\n'), 0644); err != nil {
		panic(err)
	}
}
