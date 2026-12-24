import { api } from "./http";
import type { components } from "./schema";

type Schemas = components["schemas"];

export type LearningEntry = Schemas["LearningEntry"];
export type LearningStatus = Schemas["LearningStatus"];
export type LearningFileDiagnostic = Schemas["LearningFileDiagnostic"];
export type LearningOverview = Schemas["LearningOverview"];
export type LearningSettings = Schemas["LearningSettings"];
export type EmbeddingConfig = Schemas["EmbeddingConfig"];
export type CreateLearningEntryInput = Schemas["CreateLearningEntryInput"];
export type UpdateLearningEntryInput = Schemas["UpdateLearningEntryInput"];
export type RevokeLearningEntryInput = Schemas["RevokeLearningEntryInput"];
export type LearningSettingsPatch = Schemas["LearningSettingsPatch"];
export type EmbeddingConfigPatch = Schemas["EmbeddingConfigPatch"];
export type EmbeddingTestInput = Schemas["EmbeddingTestInput"];
export type EmbeddingTestReply = Schemas["EmbeddingTestReply"];
export type LearningRebuildReply = Schemas["LearningRebuildReply"];
export type ChatReceipt = Schemas["ChatReceipt"];
export type RecallAttribution = Schemas["RecallAttribution"];
export type ThreadLearningView = Schemas["ThreadLearningView"];
export type GlobalSkillItem = Schemas["GlobalSkillItem"];
export type CustomGlobalSkill = Schemas["CustomGlobalSkill"];
export type GlobalSkillsOverview = Schemas["GlobalSkillsOverview"];
export type SaveGlobalSkillInput = Schemas["SaveGlobalSkillInput"];
export type OpenDirReply = Schemas["OpenDirReply"];

export function getLearningOverview(workspaceID = "", q = "") {
  const params = new URLSearchParams();
  if (workspaceID) params.set("workspace_id", workspaceID);
  if (q.trim()) params.set("q", q.trim());
  const suffix = params.toString();
  return api<LearningOverview>(
    `/api/v1/learning/overview${suffix ? `?${suffix}` : ""}`,
  );
}

export function createLearningEntry(input: CreateLearningEntryInput) {
  return api<LearningEntry>("/api/v1/learning/entries", "POST", input);
}

export function updateLearningEntry(
  id: string,
  patch: UpdateLearningEntryInput,
) {
  return api<LearningEntry>(
    `/api/v1/learning/entries/${encodeURIComponent(id)}`,
    "PATCH",
    patch,
  );
}

export function revokeLearningEntry(id: string, reason = "") {
  return api<LearningEntry>(
    `/api/v1/learning/entries/${encodeURIComponent(id)}/revoke`,
    "POST",
    { reason } satisfies RevokeLearningEntryInput,
  );
}

export function restoreLearningEntry(id: string) {
  return api<LearningEntry>(
    `/api/v1/learning/entries/${encodeURIComponent(id)}/restore`,
    "POST",
    {},
  );
}

export function getLearningSettings() {
  return api<LearningSettings>("/api/v1/learning/settings");
}

export function updateLearningSettings(patch: LearningSettingsPatch) {
  return api<LearningSettings>("/api/v1/learning/settings", "PATCH", patch);
}

export function testLearningEmbedding(input: EmbeddingTestInput) {
  return api<EmbeddingTestReply>(
    "/api/v1/learning/embedding/test",
    "POST",
    input,
  );
}

export function rebuildLearningIndex() {
  return api<LearningRebuildReply>("/api/v1/learning/rebuild", "POST", {});
}

export function getThreadLearning(threadID: string) {
  return api<ThreadLearningView>(
    `/api/v1/threads/${encodeURIComponent(threadID)}/learning`,
  );
}

export function getGlobalSkills() {
  return api<GlobalSkillsOverview>("/api/v1/skills/global");
}

export function saveGlobalSkill(id: string, content: string) {
  return api<GlobalSkillsOverview>(
    `/api/v1/skills/global/${encodeURIComponent(id)}`,
    "PUT",
    { content } satisfies SaveGlobalSkillInput,
  );
}

export function deleteCustomGlobalSkill(id: string) {
  return api<GlobalSkillsOverview>(
    `/api/v1/skills/global/${encodeURIComponent(id)}`,
    "DELETE",
  );
}

export function applyOfficialGlobalSkill(id: string) {
  return api<GlobalSkillsOverview>(
    `/api/v1/skills/global/${encodeURIComponent(id)}/apply-official`,
    "POST",
    {},
  );
}

export function ignoreOfficialGlobalSkillUpdate(id: string) {
  return api<GlobalSkillsOverview>(
    `/api/v1/skills/global/${encodeURIComponent(id)}/ignore-update`,
    "POST",
    {},
  );
}

export function restoreGlobalSkillBackup(id: string) {
  return api<GlobalSkillsOverview>(
    `/api/v1/skills/global/${encodeURIComponent(id)}/restore-backup`,
    "POST",
    {},
  );
}

export function openGlobalSkillsDir() {
  return api<OpenDirReply>("/api/v1/skills/global/open-dir", "POST", {});
}
