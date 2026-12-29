import type { components } from "./schema";
import { api } from "./http";

type TaskBoard = components["schemas"]["TaskBoard"];
type TaskDeletion = components["schemas"]["TaskDeletion"];
type ProjectTaskView = components["schemas"]["TaskView"];
type Run = components["schemas"]["Run"];
type Question = components["schemas"]["Question"];
type CompletionRecord = components["schemas"]["CompletionRecord"];
type BudgetAccount = components["schemas"]["BudgetAccount"];
type BudgetPolicy = components["schemas"]["BudgetPolicy"];
type TaskDeliveries = components["schemas"]["TaskDeliveries"];

export function getTaskBoard(): Promise<TaskBoard> {
  return api<TaskBoard>("/api/v1/tasks");
}

export function deleteTasks(taskIDs: string[]): Promise<TaskDeletion> {
  return api<TaskDeletion>("/api/v1/tasks/delete", "POST", {
    task_ids: taskIDs,
  });
}

export function listWorkspaceTasks(
  workspaceID: string,
): Promise<{ items: ProjectTaskView[] }> {
  return api<{ items: ProjectTaskView[] }>(
    `/api/v1/workspaces/${workspaceID}/tasks`,
  );
}

export function createWorkspaceTask(
  workspaceID: string,
  body: Record<string, unknown>,
): Promise<ProjectTaskView> {
  return api<ProjectTaskView>(
    `/api/v1/workspaces/${workspaceID}/tasks`,
    "POST",
    body,
  );
}

export function getTask(taskID: string): Promise<ProjectTaskView> {
  return api<ProjectTaskView>(`/api/v1/tasks/${taskID}`);
}

export function startTask(taskID: string): Promise<Run> {
  return api<Run>(`/api/v1/tasks/${taskID}/start`, "POST", {});
}

export function runTaskAction(
  taskID: string,
  action: string,
  requestID: string,
): Promise<unknown> {
  return api(`/api/v1/tasks/${taskID}/actions`, "POST", {
    action,
    request_id: requestID,
  });
}

export function getTaskDeliveries(taskID: string): Promise<TaskDeliveries> {
  return api<TaskDeliveries>(`/api/v1/tasks/${taskID}/deliveries`);
}

export function listTaskQuestions(
  taskID: string,
): Promise<{ items: Question[] }> {
  return api<{ items: Question[] }>(`/api/v1/tasks/${taskID}/questions`);
}

export function answerTaskQuestion(
  taskID: string,
  questionID: string,
  body: { answer: string; answer_ref: string; decision_active_ms?: number },
  revision: number,
  encode = false,
): Promise<Question> {
  const tid = encode ? encodeURIComponent(taskID) : taskID;
  const qid = encode ? encodeURIComponent(questionID) : questionID;
  return api<Question>(
    `/api/v1/tasks/${tid}/questions/${qid}/answers`,
    "POST",
    body,
    { "If-Match": String(revision) },
  );
}

export function recordTaskCompletion(
  taskID: string,
  body: Record<string, unknown>,
): Promise<CompletionRecord> {
  return api<CompletionRecord>(
    `/api/v1/tasks/${taskID}/completions`,
    "POST",
    body,
  );
}

export function getTaskBudget(taskID: string): Promise<BudgetAccount> {
  return api<BudgetAccount>(
    `/api/v1/tasks/${encodeURIComponent(taskID)}/budget`,
  );
}

export function updateTaskBudget(
  taskID: string,
  policy: BudgetPolicy,
  revision: number,
): Promise<BudgetAccount> {
  return api<BudgetAccount>(
    `/api/v1/tasks/${encodeURIComponent(taskID)}/budget`,
    "PATCH",
    { policy },
    { "If-Match": String(revision) },
  );
}

export function submitTaskInbox(
  taskID: string,
  body: Record<string, unknown>,
): Promise<unknown> {
  return api(`/api/v1/tasks/${taskID}/inbox`, "POST", body);
}

// This request can never serve as a second acceptance or a local file retry.
export function retryTaskDelivery(
  taskID: string,
  body: components["schemas"]["RetryDeliveryInput"],
) {
  return api<CompletionRecord>(
    `/api/v1/tasks/${encodeURIComponent(taskID)}/retry-delivery`,
    "POST",
    body,
  );
}

export function checkTaskDelivery(
  taskID: string,
  body: components["schemas"]["DeliveryFeedbackInput"],
): Promise<CompletionRecord> {
  return api<CompletionRecord>(
    `/api/v1/tasks/${encodeURIComponent(taskID)}/delivery-feedback`,
    "POST",
    body,
  );
}
