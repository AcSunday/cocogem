import { afterEach, expect, it, vi } from "vitest";
import {
  decideMemory,
  getWorkspaceLearningSettings,
  listMemories,
  memoryHistory,
  proposeMemory,
  runMemories,
  updateWorkspaceLearningSettings,
  type MemoryEntry,
} from "./memories";
import { setCSRF } from "./http";

afterEach(() => {
  vi.unstubAllGlobals();
  setCSRF("");
});

it("keeps personal memory separate and encodes project filters", async () => {
  const fetcher = vi.fn(async () => Response.json({ items: [] }));
  vi.stubGlobal("fetch", fetcher);
  await listMemories("");
  await listMemories("abc/def", {
    q: "R & D",
    cursor: "a+b",
    status: undefined,
    limit: 20,
  });
  await memoryHistory("id/a");
  await getWorkspaceLearningSettings("abc/def");
  await runMemories("run#a");
  expect(fetcher.mock.calls.map((call: unknown[]) => call[0])).toEqual([
    "/api/v1/me/memories",
    "/api/v1/workspaces/abc%2Fdef/memories?q=R+%26+D&cursor=a%2Bb&limit=20",
    "/api/v1/memories/id%2Fa/revisions",
    "/api/v1/workspaces/abc%2Fdef/learning-settings",
    "/api/v1/runs/run%23a/memories",
  ]);
});

it("updates workspace learning settings via PATCH with CSRF header", async () => {
  const fetcher = vi.fn(async () => Response.json({ memory_enabled: true }));
  vi.stubGlobal("fetch", fetcher);
  setCSRF("csrf");
  await updateWorkspaceLearningSettings("abc/def", {
    memory_enabled: true,
    reflection_enabled: false,
    reflection_daily_budget: 6,
  });
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/workspaces/abc%2Fdef/learning-settings",
    expect.objectContaining({
      method: "PATCH",
      headers: expect.objectContaining({ "X-CSRF-Token": "csrf" }),
      body: JSON.stringify({
        memory_enabled: true,
        reflection_enabled: false,
        reflection_daily_budget: 6,
      }),
    }),
  );
});

it("submits the approved snapshot with its original generation and request ID", async () => {
  const fetcher = vi.fn(async () => Response.json({}));
  vi.stubGlobal("fetch", fetcher);
  setCSRF("csrf");
  const proposal = {
    scope: "workspace",
    topic: "Format",
    body: "Use CSV",
    kind: "preference",
    request_id: "propose",
  };
  await proposeMemory("p", proposal);
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/workspaces/p/memories",
    expect.objectContaining({ method: "POST", body: JSON.stringify(proposal) }),
  );
  const entry = {
    id: "id/a",
    revision: 3,
    generation: 5,
    digest: "frozen",
  } as MemoryEntry;
  const decision = { action: "approve", request_id: "review" } as const;
  await decideMemory(entry, decision);
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/memories/id%2Fa/decisions",
    expect.objectContaining({
      method: "POST",
      headers: expect.objectContaining({
        "If-Match": "5",
        "X-CSRF-Token": "csrf",
      }),
      body: JSON.stringify({ ...decision, revision: 3, digest: "frozen" }),
    }),
  );
});
