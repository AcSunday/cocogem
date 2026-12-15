import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Settings, SettingsInput, System } from "../../api/client";
import { setLanguage } from "../../lib/i18n";
import { SkillsSettings } from "./SkillsSettingsTab";
import {
  SettingsConflictError,
  useGlobalSettings,
} from "./useGlobalSettings";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  localStorage.clear();
  setLanguage("zh-CN");
});

const skillsSystem = (): System =>
  ({
    models: ["default"],
    roots: [],
    model_status: "configured",
    search_status: "not_configured",
    verified: {},
    csrf_token: "test",
    limits: {},
    executors: [],
    skills: [
      {
        id: "debugging",
        name: "debugging",
        description: "Use when root cause is unknown. Not for guesses. Output: evidence.",
        version: "aaaa1111bbbb2222cccc3333dddd4444",
      },
      {
        id: "tdd",
        name: "tdd",
        description: "Use when behaviour needs red/green test. Not for docs. Output: passing test.",
        version: "eeee5555ffff66667777888899990000",
      },
      {
        id: "task-handoff",
        name: "task-handoff",
        description: "Use when delegating work. Not for solo tasks. Output: handoff receipt.",
        version: "11112222333344445555666677778888",
      },
    ],
  }) as unknown as System;

const makeSettings = (
  skill_ids: string[] | null,
  revision = 1,
): Settings => ({
  revision,
  default_coordinator_id: "",
  execution_mode: "workspace_autonomous",
  permission_epoch: 1,
  skill_ids,
});

it("selects all skills when settings.skill_ids is null and none when it is []", () => {
  const { rerender } = render(
    <SkillsSettings
      system={skillsSystem()}
      settings={makeSettings(null)}
      save={vi.fn()}
    />,
  );
  expect(screen.getByRole("switch", { name: "调试" })).toBeChecked();
  expect(screen.getByRole("switch", { name: "测试驱动" })).toBeChecked();
  expect(screen.getByRole("switch", { name: "任务交接" })).toBeChecked();
  expect(screen.getByText("已启用 3 / 3 项")).toBeVisible();
  expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();

  rerender(
    <SkillsSettings
      key="empty"
      system={skillsSystem()}
      settings={makeSettings([])}
      save={vi.fn()}
    />,
  );
  expect(screen.getByRole("switch", { name: "调试" })).not.toBeChecked();
  expect(screen.getByRole("switch", { name: "测试驱动" })).not.toBeChecked();
  expect(screen.getByRole("switch", { name: "任务交接" })).not.toBeChecked();
  expect(screen.getByText("已启用 0 / 3 项")).toBeVisible();
  expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();
});

it("toggles individual skills, sends only skill_ids, and clears dirty state on save", async () => {
  const save = vi.fn(async (input: SettingsInput) => ({
    ...makeSettings(input.skill_ids ?? null, 2),
  }));
  render(
    <SkillsSettings
      system={skillsSystem()}
      settings={makeSettings(null, 1)}
      save={save}
    />,
  );
  const user = userEvent.setup();
  const saveBtn = screen.getByRole("button", { name: "保存" });
  expect(saveBtn).toBeDisabled();

  await user.click(screen.getByRole("switch", { name: "测试驱动" }));
  expect(saveBtn).toBeEnabled();
  await user.click(saveBtn);

  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toEqual({
    skill_ids: ["debugging", "task-handoff"],
  });
  expect(Object.keys(save.mock.calls[0][0])).toEqual(["skill_ids"]);
  await waitFor(() => expect(saveBtn).toBeDisabled());
  expect(screen.getByRole("status")).toHaveTextContent("共享协作技能已保存");
});

it("supports disable-all ([]) and enable-all (full set normalized to null by server clears dirty)", async () => {
  const save = vi.fn(async (input: SettingsInput) => {
    const ids = input.skill_ids ?? [];
    // Simulate server normalization: full built-in set returns null.
    return makeSettings(ids.length === 3 ? null : ids, 2);
  });
  render(
    <SkillsSettings
      system={skillsSystem()}
      settings={makeSettings(["debugging"], 1)}
      save={save}
    />,
  );
  const user = userEvent.setup();
  const saveBtn = screen.getByRole("button", { name: "保存" });

  // Disable all -> sends []
  await user.click(screen.getByRole("button", { name: "全部停用" }));
  expect(saveBtn).toBeEnabled();
  await user.click(saveBtn);
  await waitFor(() =>
    expect(save.mock.calls[0][0]).toEqual({ skill_ids: [] }),
  );
  await waitFor(() => expect(saveBtn).toBeDisabled());

  // Enable all -> sends all built-in IDs, server normalizes to null, dirty clears cleanly.
  await user.click(screen.getByRole("button", { name: "全部启用" }));
  expect(saveBtn).toBeEnabled();
  await user.click(saveBtn);
  await waitFor(() =>
    expect(save.mock.calls[1][0]).toEqual({
      skill_ids: ["debugging", "tdd", "task-handoff"],
    }),
  );
  await waitFor(() => expect(saveBtn).toBeDisabled());
  expect(screen.getByRole("switch", { name: "调试" })).toBeChecked();
  expect(screen.getByRole("switch", { name: "测试驱动" })).toBeChecked();
  expect(screen.getByRole("switch", { name: "任务交接" })).toBeChecked();
});

it("surfaces same-field conflict and refreshes without overwriting another window's choice", async () => {
  const save = vi
    .fn()
    .mockRejectedValue(
      new SettingsConflictError("other window changed the same setting"),
    );
  const refresh = vi.fn(async () => makeSettings(["tdd"], 5));
  render(
    <SkillsSettings
      system={skillsSystem()}
      settings={makeSettings(null, 1)}
      save={save}
      refresh={refresh}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("switch", { name: "调试" }));
  await user.click(screen.getByRole("button", { name: "保存" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "其他窗口已修改该设置，已自动刷新为最新值，请核对后重试。",
  );
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(save).toHaveBeenCalledOnce();
  await waitFor(() => {
    expect(screen.getByRole("switch", { name: "调试" })).not.toBeChecked();
    expect(screen.getByRole("switch", { name: "测试驱动" })).toBeChecked();
    expect(screen.getByRole("switch", { name: "任务交接" })).not.toBeChecked();
  });
});

function createMockSettingsServer(initial: Settings) {
  let current: Settings = { ...initial };
  const patches: Array<{ ifMatch: string | null; body: SettingsInput }> = [];
  const fetchMock = vi.fn(async (path: string, options?: RequestInit) => {
    if (path !== "/api/v1/settings") return Response.json({ items: [] });
    if (!options?.method || options.method === "GET") {
      return Response.json(current);
    }
    const ifMatch = new Headers(options.headers).get("If-Match");
    const body = JSON.parse(String(options.body)) as SettingsInput;
    patches.push({ ifMatch, body });
    if (Number(ifMatch) !== current.revision) {
      return Response.json(
        { error: { code: "revision_conflict", message: "revision mismatch" } },
        { status: 412 },
      );
    }
    current = {
      ...current,
      retention_days:
        body.retention_days !== undefined
          ? body.retention_days ?? undefined
          : current.retention_days,
      skill_ids:
        body.skill_ids !== undefined
          ? body.skill_ids && body.skill_ids.length === 3
            ? null
            : body.skill_ids
          : current.skill_ids,
      revision: current.revision + 1,
    };
    return Response.json(current);
  });
  return {
    fetch: fetchMock,
    patches,
    get current() {
      return current;
    },
    external(change: Partial<Settings>) {
      current = {
        ...current,
        ...change,
        revision: current.revision + 1,
      };
    },
  };
}

function ConnectedSkillsTab() {
  const { settings, patch, refresh } = useGlobalSettings();
  if (!settings) return null;
  return (
    <SkillsSettings
      system={skillsSystem()}
      settings={settings}
      save={patch}
      refresh={refresh}
    />
  );
}

it("blocks silent overwrite when another window saves skill_ids and a background refresh lands before Save", async () => {
  const api = createMockSettingsServer(makeSettings(null, 1));
  vi.stubGlobal("fetch", api.fetch);
  vi.stubGlobal(
    "BroadcastChannel",
    class {
      addEventListener() {}
      removeEventListener() {}
      postMessage() {}
      close() {}
    },
  );
  const user = userEvent.setup();
  render(<ConnectedSkillsTab />);

  const tddSwitch = await screen.findByRole("switch", { name: "测试驱动" });
  const debuggingSwitch = screen.getByRole("switch", { name: "调试" });
  expect(tddSwitch).toBeChecked();
  expect(debuggingSwitch).toBeChecked();

  // Window A disables `tdd` without saving yet.
  await user.click(tddSwitch);
  expect(tddSwitch).not.toBeChecked();

  // Window B disables `debugging` and saves on the server, then Window A
  // receives a background refresh via storage/focus/poll.
  api.external({ skill_ids: ["tdd", "task-handoff"] });
  await act(async () => {
    window.dispatchEvent(new Event("focus"));
    await Promise.resolve();
    await Promise.resolve();
  });

  // Draft in Window A stays untouched until user attempts to save.
  expect(tddSwitch).not.toBeChecked();
  expect(debuggingSwitch).toBeChecked();

  // Window A clicks Save -> must detect conflict, send 0 PATCHes, keep Window B's
  // selection on the server, and refresh the form to Window B's latest value.
  await user.click(screen.getByRole("button", { name: "保存" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "其他窗口已修改该设置，已自动刷新为最新值，请核对后重试。",
  );
  expect(api.patches).toHaveLength(0);
  expect(api.current.skill_ids).toEqual(["tdd", "task-handoff"]);
  await waitFor(() => {
    expect(screen.getByRole("switch", { name: "调试" })).not.toBeChecked();
    expect(screen.getByRole("switch", { name: "测试驱动" })).toBeChecked();
    expect(screen.getByRole("switch", { name: "任务交接" })).toBeChecked();
  });
  expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();
});

it("auto-merges skill_ids when another window updates only an unrelated field before Save", async () => {
  const api = createMockSettingsServer({
    ...makeSettings(null, 1),
    retention_days: 14,
  });
  vi.stubGlobal("fetch", api.fetch);
  vi.stubGlobal(
    "BroadcastChannel",
    class {
      addEventListener() {}
      removeEventListener() {}
      postMessage() {}
      close() {}
    },
  );
  const user = userEvent.setup();
  render(<ConnectedSkillsTab />);

  const tddSwitch = await screen.findByRole("switch", { name: "测试驱动" });
  await user.click(tddSwitch);
  expect(tddSwitch).not.toBeChecked();

  // Window B changes retention_days (unrelated field) and Window A receives background refresh.
  api.external({ retention_days: 60 });
  await act(async () => {
    window.dispatchEvent(new Event("focus"));
    await Promise.resolve();
    await Promise.resolve();
  });

  // Window A saves its skill_ids draft: auto-merges onto revision 2 without conflict.
  await user.click(screen.getByRole("button", { name: "保存" }));

  await waitFor(() => expect(api.patches).toHaveLength(1));
  expect(api.patches[0].ifMatch).toBe("2");
  expect(api.current.retention_days).toBe(60);
  expect(api.current.skill_ids).toEqual(["debugging", "task-handoff"]);
  expect(await screen.findByRole("status")).toHaveTextContent("共享协作技能已保存");
  expect(screen.getByRole("button", { name: "保存" })).toBeDisabled();
});

it("awaits conflict refresh before re-enabling controls so a late refresh cannot clobber a new edit", async () => {
  let releaseRefresh!: (value: Settings) => void;
  const refreshPromise = new Promise<Settings>((resolve) => {
    releaseRefresh = resolve;
  });
  const save = vi
    .fn()
    .mockRejectedValue(
      new SettingsConflictError("other window changed the same setting"),
    );
  const refresh = vi.fn(() => refreshPromise);
  render(
    <SkillsSettings
      system={skillsSystem()}
      settings={makeSettings(null, 1)}
      save={save}
      refresh={refresh}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("switch", { name: "调试" }));
  await user.click(screen.getByRole("button", { name: "保存" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(
    "其他窗口已修改该设置，已自动刷新为最新值，请核对后重试。",
  );
  // While conflict refresh is still pending, switches remain disabled so user
  // cannot start editing before the latest server state arrives.
  expect(screen.getByRole("switch", { name: "调试" })).toBeDisabled();

  await act(async () => {
    releaseRefresh(makeSettings(["tdd"], 5));
    await refreshPromise;
  });

  await waitFor(() => {
    expect(screen.getByRole("switch", { name: "调试" })).toBeEnabled();
    expect(screen.getByRole("switch", { name: "调试" })).not.toBeChecked();
    expect(screen.getByRole("switch", { name: "测试驱动" })).toBeChecked();
    expect(screen.getByRole("switch", { name: "任务交接" })).not.toBeChecked();
  });
});
