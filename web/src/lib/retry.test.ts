import { expect, it } from "vitest";
import type { Run, Step } from "../api/client";
import {
  failedMemberRetries,
  isStepRetryable,
  latestTurnRunID,
  outstandingStepFailures,
  runTurns,
  selectRetryableStep,
} from "./retry";

type RunExtra = Omit<Partial<Run>, "input"> & {
  input?: Partial<Run["input"]>;
};

const run = (extra: RunExtra = {}): Run => {
  const { input: inputExtra, ...rest } = extra;
  const input = {
    retry_of_run_id: "",
    ...inputExtra,
  } as Run["input"];
  return { id: "run", status: "failed", ...rest, input } as Run;
};

it("keeps another failed member available after one member retry succeeds", () => {
  const source = run({ id: "source" });
  const repaired = run({
    id: "repair",
    status: "succeeded",
    input: { retry_of_run_id: source.id },
    retry_of_step_id: "first",
  });
  const first = { id: "first", status: "failed" } as Step;
  const second = { id: "second", status: "failed" } as Step;
  expect(
    failedMemberRetries([source, repaired], { source: [first, second] }),
  ).toEqual([{ runID: "source", step: second }]);
});

it("shows the newest failed attempt and does not repeat its source failure", () => {
  const source = run({ id: "source" });
  const repaired = run({
    id: "repair",
    input: { retry_of_run_id: source.id },
    retry_of_step_id: "first",
  });
  const first = { id: "first", status: "failed" } as Step;
  const retryStep = { id: "retry-step", status: "failed" } as Step;
  expect(
    failedMemberRetries([source, repaired], {
      source: [first],
      repair: [retryStep],
    }),
  ).toEqual([{ runID: "repair", step: retryStep }]);
  const next = run({ id: "next-user-turn", status: "succeeded" });
  expect(
    failedMemberRetries([source, repaired, next], {
      source: [first],
      repair: [retryStep],
    }),
  ).toEqual([]);
});

it("groups a member retry under the user turn it replaces", () => {
  const first = run({ id: "first" });
  const second = run({ id: "second" });
  const repair = run({
    id: "repair",
    status: "succeeded",
    input: { retry_of_run_id: first.id },
    retry_of_step_id: "member",
  });
  expect(runTurns([first, second, repair])).toEqual([
    { root: first, runs: [first, repair] },
    { root: second, runs: [second] },
  ]);
  expect(runTurns([first, repair]).map((turn) => turn.root.id)).toEqual([
    "first",
  ]);
});

it("keeps every failure in a retry chain addressable until it is replaced", () => {
  const source = run({ id: "source" });
  const repair = run({
    id: "repair",
    input: { retry_of_run_id: source.id },
    retry_of_step_id: "first",
  });
  const first = { id: "first", status: "failed" } as Step;
  const second = { id: "second", status: "failed" } as Step;
  const retryStep = { id: "retry-step", status: "failed" } as Step;
  expect(
    outstandingStepFailures([source, repair], {
      source: [first, second],
      repair: [retryStep],
    }),
  ).toEqual([
    { runID: "source", step: second },
    { runID: "repair", step: retryStep },
  ]);
  expect(latestTurnRunID([source, repair])).toBe("source");
});

it("allows retrying unstarted skipped root steps on failed or canceled runs (Guardrail 1)", () => {
  const canceled = run({ id: "canceled-run", status: "canceled" });
  const failed = run({ id: "failed-run", status: "failed" });
  const running = run({ id: "running-run", status: "running" });
  const succeeded = run({ id: "succeeded-run", status: "succeeded" });

  const rootSkipped = {
    id: "root",
    status: "skipped",
    depends_on: [],
  } as unknown as Step;
  const childSkipped = {
    id: "child",
    status: "skipped",
    depends_on: ["root"],
  } as unknown as Step;
  const rootSucceeded = {
    id: "root",
    status: "succeeded",
    depends_on: [],
  } as unknown as Step;

  // Unstarted skipped root step is retryable on canceled/failed runs, while its blocked child is not.
  expect(
    outstandingStepFailures([canceled], {
      "canceled-run": [rootSkipped, childSkipped],
    }),
  ).toEqual([{ runID: "canceled-run", step: rootSkipped }]);
  expect(
    failedMemberRetries([failed], {
      "failed-run": [rootSkipped, childSkipped],
    }),
  ).toEqual([{ runID: "failed-run", step: rootSkipped }]);
  expect(
    selectRetryableStep(canceled, [rootSkipped, childSkipped]),
  ).toEqual(rootSkipped);

  // Downstream skipped step becomes retryable once its upstream succeeded (directly or via succeeded retry).
  expect(
    isStepRetryable(failed, childSkipped, [rootSucceeded, childSkipped]),
  ).toBe(true);
  expect(
    selectRetryableStep(failed, [rootSucceeded, childSkipped]),
  ).toEqual(childSkipped);

  const repairedRoot = run({
    id: "repair-root",
    status: "succeeded",
    input: { retry_of_run_id: failed.id },
    retry_of_step_id: "root",
  });
  expect(
    isStepRetryable(failed, childSkipped, [rootSkipped, childSkipped], [
      failed,
      repairedRoot,
    ]),
  ).toBe(true);

  // Skipped steps on non-terminal (running) or succeeded runs are never retryable.
  expect(isStepRetryable(running, rootSkipped, [rootSkipped])).toBe(false);
  expect(isStepRetryable(succeeded, rootSkipped, [rootSkipped])).toBe(false);
  expect(selectRetryableStep(succeeded, [rootSkipped])).toBeUndefined();
});

it("suppresses phantom retry notices for replanned skipped downstream steps in linear and diamond DAGs", () => {
  // Linear: A (failed) -> B (skipped, depends_on: ["A"]), R1 repairs A and replans B.
  const run1 = run({ id: "run-1", status: "failed" });
  const stepA = { id: "A", status: "failed", depends_on: [] } as unknown as Step;
  const stepB = {
    id: "B",
    status: "skipped",
    depends_on: ["A"],
    agent_name: "Bob",
  } as unknown as Step;
  const r1 = run({
    id: "R1",
    status: "succeeded",
    input: { retry_of_run_id: run1.id },
    retry_of_step_id: "A",
  });
  const r1A = {
    id: "R1-A",
    status: "succeeded",
    retry_of_step_id: "A",
  } as unknown as Step;
  const r1B = {
    id: "R1-B",
    status: "succeeded",
    retry_of_step_id: "B",
  } as unknown as Step;
  const linearSteps = {
    [run1.id]: [stepA, stepB],
    [r1.id]: [r1A, r1B],
  };

  expect(outstandingStepFailures([run1, r1], linearSteps)).toEqual([]);
  expect(failedMemberRetries([run1, r1], linearSteps)).toEqual([]);

  // Diamond DAG: A1 (failed), A2 (failed) -> B (skipped, depends_on: ["A1", "A2"])
  // R1 (succeeded) repairs A1; R2 (succeeded) repairs A2 and replans B.
  const diamondRun = run({ id: "diamond-run", status: "failed" });
  const a1 = { id: "A1", status: "failed", depends_on: [] } as unknown as Step;
  const a2 = { id: "A2", status: "failed", depends_on: [] } as unknown as Step;
  const b = {
    id: "B",
    status: "skipped",
    depends_on: ["A1", "A2"],
  } as unknown as Step;
  const dr1 = run({
    id: "DR1",
    status: "succeeded",
    input: { retry_of_run_id: diamondRun.id },
    retry_of_step_id: "A1",
  });
  const dr2 = run({
    id: "DR2",
    status: "succeeded",
    input: { retry_of_run_id: diamondRun.id },
    retry_of_step_id: "A2",
  });
  const diamondStepsPartial = {
    [diamondRun.id]: [a1, a2, b],
    [dr1.id]: [{ id: "DR1-A1", status: "succeeded", retry_of_step_id: "A1" } as unknown as Step],
  };
  expect(outstandingStepFailures([diamondRun, dr1], diamondStepsPartial)).toEqual([
    { runID: diamondRun.id, step: a2 },
  ]);

  const diamondStepsComplete = {
    ...diamondStepsPartial,
    [dr2.id]: [
      { id: "DR2-A2", status: "succeeded", retry_of_step_id: "A2" } as unknown as Step,
      { id: "DR2-B", status: "succeeded", retry_of_step_id: "B" } as unknown as Step,
    ],
  };
  expect(outstandingStepFailures([diamondRun, dr1, dr2], diamondStepsComplete)).toEqual([]);
  expect(failedMemberRetries([diamondRun, dr1, dr2], diamondStepsComplete)).toEqual([]);
});

it("tracks replanned succeeded steps in isStepRetryable for downstream skipped steps", () => {
  // R1 repaired A and replanned B (succeeded), leaving C (depends_on: ["B"]) skipped in run1.
  const run1 = run({ id: "run-1", status: "failed" });
  const stepA = { id: "A", status: "failed", depends_on: [] } as unknown as Step;
  const stepB = { id: "B", status: "skipped", depends_on: ["A"] } as unknown as Step;
  const stepC = { id: "C", status: "skipped", depends_on: ["B"] } as unknown as Step;
  const r1 = run({
    id: "R1",
    status: "succeeded",
    input: { retry_of_run_id: run1.id },
    retry_of_step_id: "A",
  });
  const stepsByRun = {
    [run1.id]: [stepA, stepB, stepC],
    [r1.id]: [
      { id: "R1-A", status: "succeeded", retry_of_step_id: "A" } as unknown as Step,
      { id: "R1-B", status: "succeeded", retry_of_step_id: "B" } as unknown as Step,
    ],
  };

  expect(isStepRetryable(run1, stepB, [stepA, stepB, stepC], [run1, r1], stepsByRun)).toBe(false);
  expect(isStepRetryable(run1, stepC, [stepA, stepB, stepC], [run1, r1], stepsByRun)).toBe(true);
  expect(outstandingStepFailures([run1, r1], stepsByRun)).toEqual([
    { runID: run1.id, step: stepC },
  ]);

  // If replanned B' failed inside R1, C remains blocked on run1 (while B' is retryable on R1).
  const r1FailedB = run({
    id: "R1-fail",
    status: "failed",
    input: { retry_of_run_id: run1.id },
    retry_of_step_id: "A",
  });
  const failedStepsByRun = {
    [run1.id]: [stepA, stepB, stepC],
    [r1FailedB.id]: [
      { id: "R1-A", status: "succeeded", retry_of_step_id: "A" } as unknown as Step,
      { id: "R1-B", status: "failed", retry_of_step_id: "B" } as unknown as Step,
    ],
  };
  expect(
    isStepRetryable(run1, stepC, [stepA, stepB, stepC], [run1, r1FailedB], failedStepsByRun),
  ).toBe(false);
});

it("deduplicates accepted retries in selectRetryableStep and guards non-terminal runs in isStepRetryable", () => {
  const run1 = run({ id: "run-1", status: "failed" });
  const stepA = { id: "A", status: "failed", depends_on: [] } as unknown as Step;
  const stepC = { id: "C", status: "failed", depends_on: [] } as unknown as Step;
  const r1 = run({
    id: "R1",
    status: "queued",
    input: { retry_of_run_id: run1.id },
    retry_of_step_id: "A",
  });

  expect(selectRetryableStep(run1, [stepA, stepC], [run1, r1])).toEqual(stepC);

  const runningRun = run({ id: "running-1", status: "running" });
  const succeededRun = run({ id: "succeeded-1", status: "succeeded" });
  expect(isStepRetryable(runningRun, stepA, [stepA], [runningRun])).toBe(false);
  expect(isStepRetryable(succeededRun, stepA, [stepA], [succeededRun])).toBe(false);
  expect(selectRetryableStep(runningRun, [stepA], [runningRun])).toBeUndefined();
});

it("allows retrying interrupted peer steps in failed runs once upstream succeeded", () => {
  const failedRun = run({ id: "run-crash", status: "failed" });
  const interruptedRun = run({ id: "run-int", status: "interrupted" });
  const stepFailed = { id: "A", status: "failed", depends_on: [] } as unknown as Step;
  const peerInterrupted = { id: "B", status: "interrupted", depends_on: [] } as unknown as Step;
  const blockedChild = { id: "C", status: "interrupted", depends_on: ["A"] } as unknown as Step;
  const retryA = run({
    id: "R-A",
    status: "queued",
    input: { retry_of_run_id: failedRun.id },
    retry_of_step_id: "A",
  });

  expect(isStepRetryable(failedRun, peerInterrupted, [stepFailed, peerInterrupted])).toBe(true);
  expect(isStepRetryable(failedRun, blockedChild, [stepFailed, blockedChild])).toBe(false);
  expect(isStepRetryable(interruptedRun, peerInterrupted, [peerInterrupted])).toBe(false);
  expect(selectRetryableStep(failedRun, [stepFailed, peerInterrupted], [failedRun, retryA])).toEqual(
    peerInterrupted,
  );
});
