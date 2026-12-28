import type { Run, Step } from "../api/client";

export type RetryRef = { runID: string; step: Step };

export type RunTurn = {
  root: Run;
  runs: Run[];
};

/** The root run whose user input started this retry chain. */
export function rootRunID(run: Run, runs: Run[]): string {
  if (!run.input?.retry_of_run_id) return run.id;
  return resolveRoot(run, new Map(runs.map((item) => [item.id, item])));
}

function resolveRoot(run: Run, byID: Map<string, Run>): string {
  const seen = new Set<string>();
  while (run.input?.retry_of_run_id && !seen.has(run.id)) {
    seen.add(run.id);
    const previous = byID.get(run.input?.retry_of_run_id);
    if (!previous) break;
    run = previous;
  }
  return run.id;
}

/** Groups member retries under the user turn they replace instead of adding a new turn. */
export function runTurns(runs: Run[]): RunTurn[] {
  const byID = new Map(runs.map((run) => [run.id, run]));
  const groups = new Map<string, Run[]>();
  for (const run of runs) {
    const root = resolveRoot(run, byID);
    const group = groups.get(root) ?? [];
    group.push(run);
    groups.set(root, group);
  }
  return runs
    .filter((run) => groups.has(run.id))
    .map((root) => ({ root, runs: groups.get(root.id) ?? [root] }));
}

/** Whether an accepted retry run already covers this step directly or via replanned downstream steps. */
export function hasAcceptedRetryForStep(
  runID: string,
  stepID: string,
  runs: Run[],
  steps: Record<string, Step[]> = {},
): boolean {
  return runs.some(
    (retry) =>
      retry.input?.retry_of_run_id === runID &&
      (retry.retry_of_step_id === stepID ||
        (steps[retry.id] ?? []).some((s) => s.retry_of_step_id === stepID)),
  );
}

/** Whether a step is eligible for single-step retry under Guardrail 1. */
export function isStepRetryable(
  run: Run,
  step: Step,
  runSteps: Step[],
  runs: Run[] = [],
  stepsByRun: Record<string, Step[]> = {},
): boolean {
  if (step.resource_wait && !step.resource_wait.retry_allowed) return false;
  if (run.status !== "failed" && run.status !== "canceled") {
    return false;
  }
  const succeededIDs = new Set(
    runSteps.filter((s) => s.status === "succeeded").map((s) => s.id),
  );
  for (const retry of runs) {
    if (
      retry.input?.retry_of_run_id !== run.id ||
      retry.status !== "succeeded"
    ) {
      continue;
    }
    const retrySteps = stepsByRun[retry.id] ?? [];
    for (const s of retrySteps) {
      if (s.retry_of_step_id && s.status === "succeeded") {
        succeededIDs.add(s.retry_of_step_id);
      }
    }
    if (
      retry.retry_of_step_id &&
      !retrySteps.some((s) => s.retry_of_step_id === retry.retry_of_step_id)
    ) {
      succeededIDs.add(retry.retry_of_step_id);
    }
  }
  if (succeededIDs.has(step.id)) {
    return false;
  }
  if (step.status === "failed" || step.status === "canceled") {
    return true;
  }
  if (step.status !== "skipped") {
    return false;
  }
  return (step.depends_on ?? []).every((depID) => succeededIDs.has(depID));
}

/** Selects the primary retryable step for a run without falling back to empty-body retries. */
export function selectRetryableStep(
  run: Run,
  steps: Step[],
  runs: Run[] = [],
  stepsByRun: Record<string, Step[]> = {},
): Step | undefined {
  const candidates = steps.filter(
    (step) => !hasAcceptedRetryForStep(run.id, step.id, runs, stepsByRun),
  );
  return (
    candidates.find(
      (step) =>
        (step.status === "failed" || step.status === "canceled") &&
        isStepRetryable(run, step, steps, runs, stepsByRun),
    ) ??
    candidates.find((step) =>
      isStepRetryable(run, step, steps, runs, stepsByRun),
    )
  );
}

/** The newest failed step that has not already been replaced by a retry run. */
export function outstandingStepFailures(
  runs: Run[],
  steps: Record<string, Step[]>,
): RetryRef[] {
  return runs.flatMap((run) => {
    const runSteps = steps[run.id] ?? [];
    return runSteps
      .filter(
        (step) =>
          isStepRetryable(run, step, runSteps, runs, steps) &&
          !hasAcceptedRetryForStep(run.id, step.id, runs, steps),
      )
      .map((step) => ({ runID: run.id, step }));
  });
}

/** Outstanding failures in the latest user turn, including its member retries. */
export function failedMemberRetries(
  runs: Run[],
  steps: Record<string, Step[]>,
): RetryRef[] {
  const latest = runs.at(-1);
  if (!latest) return [];
  const byID = new Map(runs.map((run) => [run.id, run]));
  const rootID = resolveRoot(latest, byID);
  return outstandingStepFailures(
    runs.filter((run) => resolveRoot(run, byID) === rootID),
    steps,
  );
}

/** A notice belongs to one accepted user turn, not to each retry attempt. */
export function latestTurnRunID(runs: Run[]): string {
  const latest = runs.at(-1);
  return latest ? rootRunID(latest, runs) : "";
}
