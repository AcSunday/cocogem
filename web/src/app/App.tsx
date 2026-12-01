import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  api,
  APIError,
  setCSRF,
  terminal,
  mergeEvents,
  mergeMessage,
  loadThreadPage,
  applyMessageDelta,
  eventMessage,
  eventHistory,
  uploadSource,
  threadCandidates,
  applyCandidate,
  discardCandidate,
  candidateDiff,
  exportCandidateBranch,
  EVENT_WINDOW,
  type Agent,
  type Artifact,
  type Attempt,
  type BootstrapReply,
  type CandidateView,
  type Event,
  type Run,
  type RunInput,
  type RunView,
  type Settings,
  type Source,
  type SourceImport,
  type Step,
  type System,
  type Thread,
  type ThreadView,
  type Workspace,
  type ProjectTaskView,
} from "../api/client";
import { AuthScreen } from "../components/AuthScreen";
import type { Appearance } from "../components/AppearanceSelect";
import { Avatar } from "../components/Avatar";
import { BrandLogo } from "../components/BrandLogo";
import { Composer, type ComposerAttachment } from "../components/Composer";
import { ContextPanel, type PanelTab } from "../components/ContextPanel";
import { Icon } from "../components/Icon";
import { QuestionPromptCard } from "../components/QuestionPromptCard";
import { RunSegment } from "../components/RunSegment";
import { ProjectHome } from "../components/ProjectHome";
import { ProjectRail, type ProjectView } from "../components/ProjectRail";
import { StudioPage } from "../components/StudioPage";
import { TaskBoardPage } from "../components/TaskBoardPage";
import { UsagePage } from "../components/UsagePage";
import { TaskDetail } from "../components/TaskDetail";
import { TaskCreateForm } from "../components/TaskCreateForm";
import { Modal } from "../components/Modal";
import { taskFocusMeta, taskTitle } from "../lib/tasks";
import {
  failedMemberRetries,
  latestTurnRunID,
  outstandingStepFailures,
  runTurns,
} from "../lib/retry";
import { Sidebar } from "../components/Sidebar";
import { Welcome } from "../components/Welcome";
import {
  eventAttempt,
  eventRun,
  eventStep,
  mergeAttempt,
  mergeByID,
  mergeRun,
  mergeStep,
  mergeThreadView,
  withRunWarnings,
} from "./merge";
import { collectRunWindow } from "./stream";
import { AppModals, type ModalState } from "./AppModals";
import {
  PermissionDecision,
  submitPermissionDecision,
  usePermissionRequests,
  type PermissionGrantScope,
} from "../components/PermissionDecision";
import { PermissionQueue } from "../components/PermissionQueue";
import { executionModeOf, useGlobalSettings } from "./useGlobalSettings";
import { t, useLanguage } from "../lib/i18n";
import { useUnhandledRejection } from "./useUnhandledRejection";
import {
  conversationCoordinator,
  errorText,
  livenessFromAttempts,
  mergeAttemptLiveness,
  nextLiveness,
  seedLiveness,
  threadTitle,
} from "../lib/presentation";
import { scoped } from "../styles/classes";
import base from "../styles/base.module.css";
import controls from "../styles/controls.module.css";
import layout from "../styles/layout.module.css";
import conversation from "../styles/conversation.module.css";
import panels from "../styles/panels.module.css";

const cx = scoped(base, controls, layout, conversation, panels);

/** A picked file remains a local draft until the user sends the message. */
type DraftAttachment = ComposerAttachment & {
  file?: File;
  source?: SourceImport;
};

const pathSelection = () => {
  const match = location.pathname.match(
    /^\/w\/([^/]+)(?:\/(t|tasks)\/([^/]+))?/,
  );
  const viewParam = new URLSearchParams(location.search).get("view");
  const view: ProjectView =
    viewParam === "tasks"
      ? "tasks"
      : viewParam === "usage"
        ? "usage"
        : viewParam === "studio"
          ? "studio"
          : "home";
  return {
    workspace: match?.[1] ?? "",
    thread: match?.[2] === "t" ? (match?.[3] ?? "") : "",
    task: match?.[2] === "tasks" ? (match?.[3] ?? "") : "",
    view,
  };
};

export function App() {
  const [system, setSystem] = useState<System>();
  const [required, setRequired] = useState(false);
  const [error, setError] = useState("");
  const connect = useCallback(async () => {
    setError("");
    // The dev server and local service start together; retry while the
    // service is still coming up so the loading state stays visible instead
    // of flashing a one-off connection error.
    for (let attempt = 0; ; attempt++) {
      try {
        const info = await api<System>("/api/v1/system");
        setCSRF(info.csrf_token);
        setSystem(info);
        setRequired(false);
        return;
      } catch (error) {
        if (error instanceof APIError && error.status === 401) {
          setRequired(true);
          return;
        }
        const transient =
          error instanceof APIError &&
          (error.status === 0 || error.status >= 500);
        if (!transient || attempt >= 4) {
          setError(errorText(error));
          return;
        }
        await new Promise((resolve) => setTimeout(resolve, 300 * (attempt + 1)));
      }
    }
  }, []);
  useEffect(() => {
    const lock = () => {
      setCSRF("");
      setSystem(undefined);
      setRequired(true);
      try {
        sessionStorage.removeItem("cocogem-drafts");
      } catch {
        // Nothing to clear when browser storage is unavailable.
      }
    };
    window.addEventListener("cocogem:unauthorized", lock);
    void connect();
    return () => window.removeEventListener("cocogem:unauthorized", lock);
  }, [connect]);
  if (!system)
    return <AuthScreen required={required} error={error} connect={connect} />;
  return (
    <WorkspaceApp
      initialSystem={system}
      lock={async () => {
        await api("/api/v1/auth/logout", "POST", {});
        setCSRF("");
        setSystem(undefined);
        setRequired(true);
        try {
          sessionStorage.removeItem("cocogem-drafts");
        } catch {
          // Nothing to clear when browser storage is unavailable.
        }
      }}
    />
  );
}

function WorkspaceApp({
  initialSystem,
  lock,
}: {
  initialSystem: System;
  lock: () => Promise<void>;
}) {
  useLanguage();
  const [appearance, setAppearance] = useState<Appearance>(
    () =>
      (document.documentElement.dataset.appearance as Appearance) || "system",
  );
  const changeAppearance = (value: Appearance) => {
    setAppearance(value);
    document.documentElement.dataset.appearance = value;
    try {
      localStorage.setItem("cocogem-appearance", value);
    } catch {
      // The current choice still applies if browser storage is unavailable.
    }
  };
  const [system, setSystem] = useState<System>(initialSystem);
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [workspaceID, setWorkspaceID] = useState(pathSelection().workspace);
  const [threadID, setThreadID] = useState(pathSelection().thread);
  const [taskID, setTaskID] = useState(pathSelection().task);
  const [taskConversion, setTaskConversion] = useState(false);
  const [projectView, setProjectView] = useState<ProjectView>(
    pathSelection().view,
  );
  const [taskViewSwitchTarget, setTaskViewSwitchTarget] =
    useState<HTMLDivElement | null>(null);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [globalAgents, setGlobalAgents] = useState<Agent[]>([]);
  // Settings are the single global source for the permission choice; the hook
  // keeps Composer and 设置 → 权限 in sync across windows.
  const globalSettings = useGlobalSettings();
  const { settings, apply: applySettings, patch: patchSettings } = globalSettings;
  const setSettings = useCallback(
    (value: Settings) => applySettings(value),
    [applySettings],
  );
  const [threads, setThreads] = useState<Thread[]>([]);
  const [view, setView] = useState<ThreadView>();
  const [artifacts, setArtifacts] = useState<Artifact[]>([]);
  // Unapplied candidate worktrees of the open conversation; never inferred
  // from run status, because applying is always an explicit reader decision.
  const [candidates, setCandidates] = useState<CandidateView[]>([]);
  const [candidateNotice, setCandidateNotice] = useState("");
  const [attachments, setAttachments] = useState<DraftAttachment[]>([]);
  const [uploading, setUploading] = useState(false);
  const [stepsByRun, setStepsByRun] = useState<Record<string, Step[]>>({});
  const [attemptsByRun, setAttemptsByRun] = useState<Record<string, Attempt[]>>(
    {},
  );
  const [events, setEvents] = useState<Event[]>([]);
  const [livenessByRun, setLivenessByRun] = useState<Record<string, Event[]>>(
    {},
  );
  const [messageCursor, setMessageCursor] = useState("");
  const [messagePaging, setMessagePaging] = useState(false);
  const [sourceID, setSourceID] = useState("");
  const [sourceLoading, setSourceLoading] = useState(false);
  const [error, setError] = useState("");
  // Anything that escapes a handler lands in the same dismissible notice.
  useUnhandledRejection(setError);
  const [ready, setReady] = useState(false);
  const [busy, setBusy] = useState(false);
  const [modal, setModal] = useState<ModalState | null>(null);
  const [drafts, setDrafts] = useState<Record<string, string>>(() => {
    try {
      const stored = sessionStorage.getItem("cocogem-drafts");
      const parsed = stored ? (JSON.parse(stored) as unknown) : null;
      return parsed && typeof parsed === "object" && !Array.isArray(parsed)
        ? (parsed as Record<string, string>)
        : {};
    } catch {
      return {};
    }
  });
  const memberRetryKeys = useRef(new Map<string, string>());
  const [tab, setTab] = useState<PanelTab>("artifacts");
  const [source, setSource] = useState<Source>();
  const [artifact, setArtifact] = useState<Artifact>();
  const [artifactRef, setArtifactRef] = useState<Artifact>();
  const [connection, setConnection] = useState("");
  const [newMessages, setNewMessages] = useState(false);
  const [pendingRequest, setPendingRequest] = useState(false);
  const [steeringReceipt, setSteeringReceipt] = useState("");
  const [navOpen, setNavOpen] = useState(false);
  const [panelOpen, setPanelOpen] = useState(false);
  // Live streaming waits until the current run's recent window is seeded.
  const [seededRunID, setSeededRunID] = useState("");
  const timeline = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if ((!threadID && !taskID) && timeline.current) {
      timeline.current.scrollTop = 0;
    }
  }, [threadID, taskID, projectView, workspaceID]);
  useEffect(() => {
    // Global surfaces (tasks, token usage) do not share the workspace drawer
    // or conversation panel.
    if (taskID || (!threadID && projectView !== "home")) {
      setNavOpen(false);
      setPanelOpen(false);
    }
  }, [taskID, threadID, projectView]);
  const activeCandidates = !taskID && threadID ? candidates : [];
  const pendingChangedFiles = activeCandidates.reduce(
    (sum, item) => sum + (item.verification.changed_paths?.length ?? 0),
    0,
  );
  const pendingCandidateTone = activeCandidates.some(
    (item) => item.verification.state === "unverified_mutation",
  )
    ? "warn"
    : activeCandidates.some((item) => item.verification.state === "verified")
      ? "verified"
      : "muted";
  const candidateSignature =
    activeCandidates.length > 0
      ? `${threadID}:${activeCandidates
          .map((item) => item.execution.id)
          .sort()
          .join(",")}`
      : "";
  const autoOpenedCandidateKey = useRef("");
  useLayoutEffect(() => {
    if (!candidateSignature) {
      autoOpenedCandidateKey.current = "";
      return;
    }
    if (autoOpenedCandidateKey.current === candidateSignature) return;
    autoOpenedCandidateKey.current = candidateSignature;
    setTab("changes");
    const compactViewport =
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(max-width: 900px)").matches;
    if (!compactViewport) {
      setPanelOpen(true);
    }
  }, [candidateSignature]);
  const follows = useRef(true);
  const currentThread = useRef(threadID);
  const currentWorkspace = useRef(workspaceID);
  const currentTask = useRef(taskID);
  const currentProjectView = useRef(projectView);
  currentWorkspace.current = workspaceID;
  currentThread.current = threadID;
  currentTask.current = taskID;
  currentProjectView.current = projectView;
  const refreshGeneration = useRef(0);
  const sourceGeneration = useRef(0);
  // Page browsing replaces the page instead of accumulating all history.
  const messageCursorRef = useRef("");
  const viewCursor = useRef("");
  // These stay outside the bounded event window so reconnect/eviction cannot
  // reorder SSE or erase a liveness warning.
  const confirmedSeq = useRef<Record<string, number>>({});
  const appliedDelta = useRef<Record<string, number>>({});
  const snapshotSeq = useRef<Record<string, number>>({});
  // Sequence of the last message event actually merged, per message id.
  const messageWatermark = useRef<Record<string, number>>({});
  // Steps of finished runs never change, so they are fetched once per run.
  const settledSteps = useRef(new Set<string>());
  const pendingSubmission = useRef(
    new Map<string, { input: RunInput; key: string; threadID: string }>(),
  );
  const bootstrapKeys = useRef<Record<string, string>>({});
  const studioSubmissions = useRef(
    new Map<string, { message: string; key: string; threadID?: string }>(),
  );
  const workspace = workspaces.find((item) => item.id === workspaceID);
  const runs = view?.runs ?? [];
  const currentRun = runs.at(-1);
  const turns = runTurns(runs);
  const memberFailures = failedMemberRetries(runs, stepsByRun);
  // Tool activity belongs to each run's own reply, so the live window is kept
  // for the run that is currently streaming (the latest one).
  const inspectedRun = currentRun;
  const latestLiveness = inspectedRun
    ? livenessByRun[inspectedRun.id]
    : undefined;
  // Pending tool authorizations are read from the server, never inferred from
  // the bounded live event window (a refresh must still find the blocked call).
  const permissions = usePermissionRequests(threadID, currentRun);
  const permissionRequestFor = (requestID: string) =>
    permissions.items.find(
      (item) => item.id === requestID || item.request_id === requestID,
    );
  const decidePermission = useCallback(
    async (
      requestID: string,
      decision: "allow_once" | "allow_conversation" | "deny",
      grantScope?: PermissionGrantScope,
    ) => {
      const request = permissions.items.find(
        (item) => item.id === requestID || item.request_id === requestID,
      );
      if (!request) {
        // A request that is no longer listed cannot be decided from here; the
        // user must re-open the pending queue after a refresh.
        throw new Error(
          t(
            "该授权请求已不在待处理列表中，请刷新后重试。",
            "This approval request is no longer in the pending list; please refresh and try again.",
          ),
        );
      }
      try {
        await submitPermissionDecision(request, decision, grantScope);
      } finally {
        // Re-read in both cases: a conflict must show the true server state
        // instead of leaving a stale card that looks decidable.
        await permissions.request();
        if (currentWorkspace.current) {
          void loadThreads(currentWorkspace.current).catch(() => undefined);
        }
      }
      // The decision answers exactly this blocked call. It never submits the
      // Composer draft and never restarts the root task.
    },
    [permissions],
  );
  const mode = executionModeOf(settings);
  // The plan-only switch is a per-turn lock, not a permission mode: it resets
  // after a successful send and never touches the global epoch.
  const [planOnly, setPlanOnly] = useState(false);
  const active = runs.some((run) => !terminal(run.status));
  const available = agents.filter((agent) => !agent.disabled);
  const newThreadMembers = [...available].sort(
    (a, b) =>
      Number(b.id === settings?.default_coordinator_id) -
      Number(a.id === settings?.default_coordinator_id),
  );
  const draftKey = threadID || `new:${workspaceID}`;
  const draft = drafts[draftKey] ?? "";
  const threadMembers = view
    ? available.filter((agent) => view.thread.agent_ids?.includes(agent.id))
    : threadID
      ? []
      : newThreadMembers.slice(0, 4);
  // Existing conversations keep their own coordinator; a new one previews the
  // same default/fallback the server applies when creating it.
  const coordinatorID = threadID
    ? (view?.thread.coordinator_id ?? "")
    : conversationCoordinator(
        threadMembers,
        settings?.default_coordinator_id ?? "",
      );
  const coordinatorMember = agents.find((agent) => agent.id === coordinatorID);
  const coordinator = coordinatorMember
    ? {
        name: coordinatorMember.display_name,
        fallback:
          !threadID &&
          !!settings?.default_coordinator_id &&
          coordinatorID !== settings.default_coordinator_id,
      }
    : undefined;
  const updateDraft = (value: string) =>
    setDrafts((current) => ({ ...current, [draftKey]: value }));

  /**
   * The global permission is written through the field-merge settings PATCH.
   * Only `execution_mode` is sent, so the collaboration defaults, assignments
   * and retention are never overwritten, and a concurrent editor of another
   * field is merged rather than clobbered by a stale whole-object save.
   */
  const changeExecutionMode = useCallback(
    async (mode: string) => {
      if (executionModeOf(settings) === mode) return;
      await patchSettings({ execution_mode: mode });
    },
    [settings, patchSettings],
  );

  const navigate = useCallback(
    (
      ws: string,
      th = "",
      push = true,
      task = "",
      view?: ProjectView,
    ) => {
    const nextView = view ?? (task ? "tasks" : "home");
    // Re-selecting the current destination must not clear the loaded view:
    // none of the thread effects would rerun for the same thread id.
    if (
      ws === currentWorkspace.current &&
      th === currentThread.current &&
      task === currentTask.current &&
      nextView === currentProjectView.current
    ) {
      setNavOpen(false);
      return;
    }
    setNavOpen(false);
    setPanelOpen(false);
    setPendingRequest(pendingSubmission.current.has(th));
    setSteeringReceipt("");
    setPlanOnly(false);
    currentThread.current = th;
    currentWorkspace.current = ws;
    currentTask.current = task;
    currentProjectView.current = nextView;
    refreshGeneration.current++;
    setWorkspaceID(ws);
    setThreadID(th);
    setTaskID(task);
    setProjectView(nextView);
    setView(undefined);
    setEvents([]);
    setLivenessByRun({});
    setSeededRunID("");
    setStepsByRun({});
    setAttemptsByRun({});
    settledSteps.current.clear();
    setArtifacts([]);
    setAttachments([]);
    setUploading(false);
    setSource(undefined);
    setSourceID("");
    setSourceLoading(false);
    sourceGeneration.current++;
    setArtifactRef(undefined);
    messageCursorRef.current = "";
    viewCursor.current = "";
    setMessageCursor("");
    setMessagePaging(false);
    follows.current = true;
    confirmedSeq.current = {};
    appliedDelta.current = {};
    snapshotSeq.current = {};
    messageWatermark.current = {};
    if (push) {
      const query =
        !task &&
        !th &&
        (nextView === "tasks" || nextView === "usage" || nextView === "studio")
          ? `?view=${nextView}`
          : "";
      history.pushState(
        {},
        "",
        ws
          ? `/w/${ws}${task ? `/tasks/${task}` : th ? `/t/${th}` : ""}${query}`
          : `/${query}`,
      );
    }
  }, []);
  const loadSpaces = useCallback(async () => {
    const result = await api<{ items: Workspace[] }>("/api/v1/workspaces");
    setWorkspaces(result.items ?? []);
    return result.items ?? [];
  }, []);
  const loadGlobalAgents = useCallback(async () => {
    const result = await api<{ items: Agent[] }>("/api/v1/agents");
    setGlobalAgents(result.items ?? []);
  }, []);
  const refreshSettings = globalSettings.refresh;
  const loadSettings = useCallback(async () => {
    await refreshSettings();
  }, [refreshSettings]);
  const loadMembers = useCallback(async (id: string) => {
    const result = await api<{ items: Agent[] }>(
      `/api/v1/workspaces/${id}/agents`,
    );
    if (currentWorkspace.current === id) setAgents(result.items ?? []);
  }, []);
  const loadThreads = useCallback(async (id: string) => {
    const items: Thread[] = [];
    let cursor = "";
    do {
      const result = await api<{ items: Thread[]; next_cursor: string }>(
        `/api/v1/workspaces/${id}/threads?limit=100&cursor=${cursor}`,
      );
      items.push(...(result.items ?? []));
      cursor = result.next_cursor;
    } while (cursor);
    if (currentWorkspace.current === id) setThreads(items);
  }, []);
  // Deleting from the conversation list is recoverable: move it to the trash
  // immediately and reserve confirmation for permanent deletion.
  async function trashThread(thread: Thread) {
    setError("");
    try {
      await api(`/api/v1/threads/${thread.id}`, "DELETE");
      pendingSubmission.current.delete(thread.id);
      setThreads((current) =>
        current.filter((item) => item.id !== thread.id),
      );
      const id = thread.workspace_id || currentWorkspace.current;
      if (thread.id === currentThread.current) navigate(id);
      await loadThreads(id);
    } catch (failure) {
      setError(errorText(failure));
    }
  }
  const refreshThread = useCallback(
    async (id: string, cursor = messageCursorRef.current) => {
      const generation = ++refreshGeneration.current;
      // Anything applied after this point is newer than the HTTP snapshot.
      const startConfirmed = { ...confirmedSeq.current };
      const result = await loadThreadPage(id, cursor);
      const [deliverables, candidateItems] = await Promise.all([
        api<{ items: Artifact[] }>(`/api/v1/threads/${id}/artifacts`),
        threadCandidates(id),
      ]);
      if (
        currentThread.current !== id ||
        generation !== refreshGeneration.current
      )
        return;
      const samePage = cursor === viewCursor.current;
      setView((current) =>
        mergeThreadView(
          current,
          result,
          samePage,
          startConfirmed,
          messageWatermark.current,
        ),
      );
      viewCursor.current = cursor;
      setArtifacts(deliverables.items ?? []);
      setCandidates(candidateItems);
      const stale = result.runs.filter(
        (run) => !settledSteps.current.has(run.id),
      );
      const loaded = await Promise.all(
        stale.map((run) => api<RunView>(`/api/v1/runs/${run.id}`)),
      );
      if (
        currentThread.current !== id ||
        generation !== refreshGeneration.current
      )
        return;
      for (const item of loaded) {
        if (terminal(item.run.status)) settledSteps.current.add(item.run.id);
        // A run view's attempt snapshots are the current liveness truth; the
        // bounded event window may no longer contain the warning.
        const attempts = item.attempts ?? [];
        if (attempts.length)
          setLivenessByRun((current) =>
            withRunWarnings(
              current,
              item.run.id,
              mergeAttemptLiveness(
                current[item.run.id] ?? [],
                attempts,
                item.run.id,
              ),
            ),
          );
      }
      setStepsByRun((current) => ({
        ...current,
        ...Object.fromEntries(
          loaded.map((item) => [
            item.run.id,
            mergeByID(current[item.run.id], item.steps ?? [], mergeStep),
          ]),
        ),
      }));
      setAttemptsByRun((current) => ({
        ...current,
        ...Object.fromEntries(
          loaded.map((item) => [
            item.run.id,
            mergeByID(current[item.run.id], item.attempts ?? [], mergeAttempt),
          ]),
        ),
      }));
    },
    [],
  );

  useEffect(() => {
    let canceled = false;
    async function initialize() {
      try {
        const [spaces] = await Promise.all([
          loadSpaces(),
          loadGlobalAgents(),
          loadSettings(),
        ]);
        if (!workspaceID && spaces.length)
          navigate(spaces[0].id, "", true, "", currentProjectView.current);
        setReady(true);
      } catch (error) {
        if (!canceled) setError(errorText(error));
      }
    }
    void initialize();
    return () => {
      canceled = true;
    };
    // Initialization runs once for each unlocked session.
  }, []);
  useEffect(() => {
    const pop = () => {
      const next = pathSelection();
      navigate(next.workspace, next.thread, false, next.task, next.view);
    };
    addEventListener("popstate", pop);
    return () => removeEventListener("popstate", pop);
  }, []);
  useEffect(() => {
    if (!navOpen && !panelOpen) return;
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !document.querySelector("dialog[open]")) {
        setNavOpen(false);
        setPanelOpen(false);
        if (panelOpen) document.getElementById("context-toggle")?.focus();
      }
    };
    addEventListener("keydown", escape);
    return () => removeEventListener("keydown", escape);
  }, [navOpen, panelOpen]);
  useEffect(() => {
    try {
      const kept = Object.fromEntries(
        Object.entries(drafts).filter(([, value]) => value !== ""),
      );
      if (Object.keys(kept).length) {
        sessionStorage.setItem("cocogem-drafts", JSON.stringify(kept));
      } else {
        sessionStorage.removeItem("cocogem-drafts");
      }
    } catch {
      // Drafts still work in memory when browser storage is unavailable.
    }
  }, [drafts]);
  useEffect(() => {
    if (ready && workspaceID) {
      void Promise.all([
        loadMembers(workspaceID),
        loadThreads(workspaceID),
        loadGlobalAgents(),
      ]).catch((error) => setError(errorText(error)));
    } else if (ready) {
      setAgents([]);
      setThreads([]);
    }
  }, [ready, workspaceID, loadMembers, loadThreads, loadGlobalAgents]);
  // A bounded visible-page refresh keeps sidebar statuses current when another
  // tab, a scheduled run, or a conversation that is not open changes state.
  useEffect(() => {
    if (!ready || !workspaceID) return;
    let inFlight = false;
    const refresh = async () => {
      if (document.visibilityState !== "visible" || inFlight) return;
      inFlight = true;
      try {
        await loadThreads(workspaceID);
      } catch {
        // The main actions surface errors; background polling stays quiet.
      } finally {
        inFlight = false;
      }
    };
    const timer = setInterval(() => void refresh(), 2000);
    const onVisibility = () => void refresh();
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [ready, workspaceID, loadThreads]);
  useEffect(() => {
    if (ready && threadID) {
      setView(undefined);
      setCandidates([]);
      setCandidateNotice("");
      setEvents([]);
      void refreshThread(threadID).catch((error) => setError(errorText(error)));
    }
  }, [ready, threadID, refreshThread]);
  useEffect(() => {
    if (!inspectedRun) return;
    const id = inspectedRun.id;
    const thread = threadID;
    let canceled = false;
    async function seed() {
      // The run view cursor is the end of the replay window, not proof that the
      // loaded message page already contains those deltas. Apply the seed
      // snapshots first and only then advance the confirmed high-water mark.
      let cursor = 0;
      let snapshotWarnings: Event[] | undefined;
      try {
        const detail = await api<RunView>(`/api/v1/runs/${id}`);
        if (typeof detail.cursor === "number")
          cursor = Math.max(cursor, detail.cursor);
        if (canceled) return;
        if (detail.run?.id === id) {
          const snapshot = detail.run;
          setView((current) => {
            if (!current || current.thread.id !== thread) return current;
            const runs = current.runs.map((run) =>
              run.id === id ? mergeRun(run, snapshot) : run,
            );
            return runs.every((run, index) => run === current.runs[index])
              ? current
              : { ...current, runs };
          });
          if (terminal(snapshot.status)) settledSteps.current.add(id);
        }
        if (Array.isArray(detail.steps))
          setStepsByRun((current) => ({
            ...current,
            [id]: mergeByID(current[id], detail.steps ?? [], mergeStep),
          }));
        const detailAttempts = detail.attempts ?? [];
        if (Array.isArray(detail.attempts)) {
          setAttemptsByRun((current) => ({
            ...current,
            [id]: mergeByID(current[id], detailAttempts, mergeAttempt),
          }));
          // Snapshots restore warnings older than the recent event window and
          // a missing warning is the backend's clear signal.
          if (detailAttempts.length) {
            snapshotWarnings = livenessFromAttempts(detailAttempts, id);
            setLivenessByRun((current) =>
              withRunWarnings(
                current,
                id,
                mergeAttemptLiveness(current[id] ?? [], detailAttempts, id),
              ),
            );
          }
        }
      } catch (error) {
        if (canceled) return;
        setError(errorText(error));
      }
      if (canceled) return;
      // Seed only the recent window; full history stays in EventHistory.
      const after = Math.max(0, cursor - EVENT_WINDOW);
      try {
        const page = await eventHistory(
          id,
          after ? String(after) : "",
          EVENT_WINDOW,
        );
        if (canceled) return;
        const items = [...(page.items ?? [])].sort((a, b) => a.seq - b.seq);
        const window = collectRunWindow(items, id);
        const {
          events: seeded,
          messages,
          steps,
          attempts,
          run: runSnapshot,
          newest,
        } = window;
        setEvents(seeded);
        const warningsSnapshot = snapshotWarnings;
        setLivenessByRun((current) => {
          const runEvents = items.filter((event) => event.run_id === id);
          // Attempt snapshots were taken at cursor; older warnings in the
          // replay window are already reflected (or cleared) there.
          const warnings =
            warningsSnapshot !== undefined
              ? seedLiveness(
                  warningsSnapshot,
                  runEvents.filter((event) => event.seq > cursor),
                )
              : seedLiveness(current[id] ?? [], runEvents);
          return withRunWarnings(current, id, warnings);
        });
        if (messages.length)
          setView((current) => {
            if (!current || current.thread.id !== thread) return current;
            const index = new Map(
              current.messages.items.map((message, at) => [message.id, at]),
            );
            const next = current.messages.items.slice();
            for (const { message } of messages) {
              const at = index.get(message.id);
              if (at !== undefined) next[at] = mergeMessage(next[at], message);
              else if (messageCursorRef.current === "") {
                index.set(message.id, next.length);
                next.push(message);
              }
            }
            const changed =
              next.length !== current.messages.items.length ||
              next.some(
                (message, at) => message !== current.messages.items[at],
              );
            return changed
              ? { ...current, messages: { ...current.messages, items: next } }
              : current;
          });
        for (const { seq, message } of messages)
          messageWatermark.current[message.id] = Math.max(
            messageWatermark.current[message.id] ?? 0,
            seq,
          );
        if (runSnapshot)
          setView((current) => {
            if (!current || current.thread.id !== thread) return current;
            const runs = current.runs.map((run) =>
              run.id === id ? mergeRun(run, runSnapshot) : run,
            );
            return runs.every((run, index) => run === current.runs[index])
              ? current
              : { ...current, runs };
          });
        if (steps.length)
          setStepsByRun((current) => ({
            ...current,
            [id]: mergeByID(current[id], steps, mergeStep),
          }));
        if (attempts.length)
          setAttemptsByRun((current) => ({
            ...current,
            [id]: mergeByID(current[id], attempts, mergeAttempt),
          }));
        confirmedSeq.current[id] = Math.max(
          confirmedSeq.current[id] ?? 0,
          cursor,
          newest,
        );
        // Only events actually merged into the loaded page may suppress later
        // deltas; the run view cursor alone is not a message watermark.
        snapshotSeq.current[id] = Math.max(
          snapshotSeq.current[id] ?? 0,
          newest,
        );
      } catch (error) {
        if (canceled) return;
        // Streaming still starts from the snapshot high-water mark; older
        // events remain available through the on-demand history panel.
        setError(errorText(error));
        confirmedSeq.current[id] = Math.max(
          confirmedSeq.current[id] ?? 0,
          cursor,
        );
        // Initialize snapshotSeq from the run cursor on history failure so live
        // message_delta frames emitted after cursor are not dropped forever.
        snapshotSeq.current[id] = Math.max(
          snapshotSeq.current[id] ?? 0,
          cursor,
        );
      } finally {
        if (!canceled) {
          setSeededRunID(id);
          // One bounded refresh makes the thread snapshot agree with the run
          // view without polling; later frames still merge by message id.
          void refreshThread(thread).catch((error) =>
            setError(errorText(error)),
          );
        }
      }
    }
    void seed();
    return () => {
      canceled = true;
    };
  }, [inspectedRun?.id, threadID, refreshThread]);
  useEffect(() => {
    if (!inspectedRun || seededRunID !== inspectedRun.id) return;
    // Finished runs have nothing to stream; their history stays paged.
    if (terminal(inspectedRun.status)) return;
    const id = inspectedRun.id;
    const thread = threadID;
    const after = confirmedSeq.current[id] ?? 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let disposed = false;
    let sseRefreshing = false;
    let sseRefreshQueued = false;
    const scheduleSSERefresh = () => {
      if (disposed) return;
      if (sseRefreshing) {
        sseRefreshQueued = true;
        return;
      }
      if (timer) return;
      timer = setTimeout(() => {
        timer = undefined;
        if (disposed) return;
        sseRefreshing = true;
        void refreshThread(thread)
          .catch((error) => setError(errorText(error)))
          .finally(() => {
            sseRefreshing = false;
            if (!disposed && sseRefreshQueued) {
              sseRefreshQueued = false;
              scheduleSSERefresh();
            }
          });
      }, 80);
    };
    const stream = new EventSource(
      `/api/v1/runs/${id}/events${after ? `?after=${after}` : ""}`,
    );
    setConnection(t("正在连接", "Connecting"));
    stream.onopen = () => setConnection(t("实时连接", "Live"));
    stream.onmessage = (message) => {
      const event = JSON.parse(message.data) as Event;
      // Replayed or cross-run frames must not move the cursor, apply a delta,
      // clear a warning, or trigger a reload.
      if (event.run_id !== id || event.seq <= (confirmedSeq.current[id] ?? 0))
        return;
      confirmedSeq.current[id] = event.seq;
      setEvents((current) => mergeEvents(current, event, EVENT_WINDOW * 5));
      setLivenessByRun((current) => {
        const previous = current[event.run_id];
        const next = nextLiveness(previous ?? [], event);
        return withRunWarnings(current, event.run_id, next);
      });
      // Run, permission, question and task lifecycle frames change sidebar &
      // header capsule projections; refresh them immediately instead of waiting
      // for background polling.
      if (
        event.type.startsWith("run_") ||
        event.type.startsWith("permission_") ||
        event.type.startsWith("question_") ||
        event.type.startsWith("task_")
      ) {
        void loadThreads(workspaceID);
        if (
          event.type.startsWith("permission_") ||
          event.type === "run_finished"
        ) {
          void permissions.request();
        }
      }
      // Fold run/step/attempt/message lifecycle frames straight from SSE so
      // replying members and their chat bubbles appear immediately instead of
      // waiting for an HTTP refresh round-trip.
      const nextRun = eventRun(event);
      if (nextRun?.id === id) {
        setView((current) => {
          if (!current || current.thread.id !== thread) return current;
          const runs = current.runs.map((run) =>
            run.id === id ? mergeRun(run, nextRun) : run,
          );
          return runs.every((run, index) => run === current.runs[index])
            ? current
            : { ...current, runs };
        });
      }
      const nextStep = eventStep(event);
      if (nextStep?.run_id === id) {
        setStepsByRun((current) => ({
          ...current,
          [id]: mergeByID(current[id], [nextStep], mergeStep),
        }));
      }
      const nextAttempt = eventAttempt(event);
      if (nextAttempt?.run_id === id) {
        setAttemptsByRun((current) => ({
          ...current,
          [id]: mergeByID(current[id], [nextAttempt], mergeAttempt),
        }));
      }
      if (
        event.type === "message_started" ||
        event.type === "message_finished"
      ) {
        const incoming = eventMessage(event);
        if (incoming && incoming.run_id === id) {
          messageWatermark.current[incoming.id] = Math.max(
            messageWatermark.current[incoming.id] ?? 0,
            event.seq,
          );
          setView((current) => {
            if (!current || current.thread.id !== thread) return current;
            const at = current.messages.items.findIndex(
              (item) => item.id === incoming.id,
            );
            if (at >= 0) {
              const merged = mergeMessage(current.messages.items[at], incoming);
              if (merged === current.messages.items[at]) return current;
              const items = current.messages.items.slice();
              items[at] = merged;
              return { ...current, messages: { ...current.messages, items } };
            }
            if (messageCursorRef.current !== "") return current;
            return {
              ...current,
              messages: {
                ...current.messages,
                items: [...current.messages.items, incoming],
              },
            };
          });
        }
      }
      // Replayed deltas predate the loaded snapshot; only newer ones update it.
      if (
        event.type === "message_delta" &&
        event.seq > (appliedDelta.current[event.run_id] ?? 0) &&
        event.seq >
          (snapshotSeq.current[event.run_id] ?? Number.MAX_SAFE_INTEGER)
      ) {
        appliedDelta.current[event.run_id] = event.seq;
        const data =
          event.data && typeof event.data === "object"
            ? (event.data as Record<string, unknown>)
            : {};
        const messageID =
          typeof data.message_id === "string" ? data.message_id : "";
        if (messageID) messageWatermark.current[messageID] = event.seq;
        const snapshotMessage = eventMessage(event);
        setView((current) => {
          if (!current) return current;
          const items = applyMessageDelta(current.messages.items, event);
          if (items !== current.messages.items) {
            return { ...current, messages: { ...current.messages, items } };
          }
          if (
            snapshotMessage &&
            snapshotMessage.run_id === id &&
            messageCursorRef.current === "" &&
            !current.messages.items.some(
              (item) => item.id === snapshotMessage.id,
            )
          ) {
            return {
              ...current,
              messages: {
                ...current.messages,
                items: [...current.messages.items, snapshotMessage],
              },
            };
          }
          return current;
        });
      }
      scheduleSSERefresh();
      if (event.type === "run_finished") {
        stream.close();
        setConnection("");
        if (timer) {
          clearTimeout(timer);
          timer = undefined;
        }
        sseRefreshQueued = false;
        void refreshThread(thread);
      }
    };
    stream.onerror = () => {
      setConnection(
        t("连接中断，正在重新连接", "Connection interrupted, reconnecting"),
      );
      void api<System>("/api/v1/system").catch((error) => {
        if (!(error instanceof APIError && error.status === 401))
          setError(errorText(error));
      });
    };
    return () => {
      disposed = true;
      stream.close();
      if (timer) clearTimeout(timer);
    };
  }, [
    inspectedRun?.id,
    inspectedRun?.status,
    seededRunID,
    threadID,
    workspaceID,
    refreshThread,
    loadThreads,
  ]);
  useEffect(() => {
    const element = timeline.current;
    if (!element || !view) return;
    if (follows.current) {
      element.scrollTop = element.scrollHeight;
      setNewMessages(false);
    } else if (!messageCursorRef.current) setNewMessages(true);
  }, [view?.messages.items, stepsByRun]);

  async function createThread(text: string) {
    let thread: Thread;
    if (!workspaceID || available.length < 1) {
      const key =
        bootstrapKeys.current[draftKey] ??
        (bootstrapKeys.current[draftKey] = crypto.randomUUID());
      const bootstrapped = await api<BootstrapReply>(
        "/api/v1/bootstrap",
        "POST",
        { workspace_id: workspaceID, title: threadTitle(text) },
        { "Idempotency-Key": key },
      );
      thread = bootstrapped.thread;
      currentWorkspace.current = bootstrapped.workspace.id;
      setWorkspaceID(bootstrapped.workspace.id);
      setWorkspaces((current) => [
        ...current.filter((item) => item.id !== bootstrapped.workspace.id),
        bootstrapped.workspace,
      ]);
      setAgents(bootstrapped.agents ?? []);
      setGlobalAgents((current) =>
        mergeByID(current, bootstrapped.agents ?? [], (_old, next) => next),
      );
    } else {
      thread = await api<Thread>(
        `/api/v1/workspaces/${workspaceID}/threads`,
        "POST",
        {
          title: threadTitle(text),
          // The server applies the global default coordinator when omitted.
          agent_ids: newThreadMembers
            .slice(0, system.limits?.thread_members ?? 32)
            .map((agent) => agent.id),
        },
      );
    }
    currentThread.current = thread.id;
    setTaskID("");
    setDrafts((current) => ({
      ...current,
      [thread.id]: current[`new:${workspaceID}`] ?? text,
    }));
    setThreadID(thread.id);
    history.pushState({}, "", `/w/${thread.workspace_id}/t/${thread.id}`);
    await loadThreads(thread.workspace_id);
    return thread.id;
  }
  function attach(file: File) {
    if (attachments.length >= 5) {
      setError(
        t(
          "每次任务最多选择 5 份上传资料",
          "You can attach up to 5 files per message",
        ),
      );
      return;
    }
    if (file.size > 8 * 1024 * 1024) {
      setError(
        t("资料原件不能超过 8 MiB", "Each file cannot exceed 8 MiB"),
      );
      return;
    }
    // Keep the original local until send. Picking a file must not create a
    // conversation the user may decide not to start.
    setError("");
    setAttachments((current) => [
      ...current,
      {
        id: crypto.randomUUID(),
        file,
        title: file.name,
        file_name: file.name,
      },
    ]);
  }
  async function uploadAttachments(
    targetThreadID: string,
    items: DraftAttachment[],
  ) {
    if (!items.some((item) => item.file && !item.source)) return items;
    setUploading(true);
    const next = [...items];
    try {
      for (let index = 0; index < next.length; index++) {
        const item = next[index];
        if (!item.file || item.source) continue;
        const imported = await uploadSource(targetThreadID, item.file);
        next[index] = {
          id: imported.id,
          source: imported,
          title: imported.title || item.title,
          file_name: imported.file_name || item.file_name,
          kind: imported.kind,
          parse_error: imported.parse_error,
        };
        setAttachments([...next]);
      }
      return next;
    } finally {
      setUploading(false);
    }
  }
  async function send(inputOverride?: RunInput) {
    if (busy) return;
    setBusy(true);
    setError("");
    setSteeringReceipt("");
    try {
      const text = inputOverride?.message ?? draft;
      if (!text.trim())
        throw new Error(t("请输入问题", "Please enter a message"));
      if (active) {
        if (!currentRun?.task_id)
          throw new Error(
            t(
              "当前对话尚未转为任务，请等待本轮回复完成后再继续提问。",
              "This conversation is not linked to a task yet; please wait for the current reply to finish before sending a follow-up.",
            ),
          );
        const key = crypto.randomUUID();
        await api(`/api/v1/tasks/${currentRun.task_id}/inbox`, "POST", {
          source_message_id: crypto.randomUUID(),
          expected_revision: currentRun.task_revision,
          kind: "supplement",
          body: text,
          application_policy: "next_boundary",
          idempotency_key: key,
        });
        setSteeringReceipt(
          t(
            "已收到补充内容，将在当前步骤完成后立即应用。",
            "Received your supplement; it will be applied after the current step finishes.",
          ),
        );
        setDrafts((current) => ({
          ...current,
          [draftKey]: current[draftKey] === text ? "" : current[draftKey],
        }));
        return;
      }
      const id = threadID || (await createThread(text));
      const uploaded = inputOverride
        ? attachments
        : await uploadAttachments(id, attachments);
      let input: RunInput = inputOverride
        ? structuredClone(inputOverride)
        : {
            message: text,
            targets: [],
            source_urls: [],
            source_ids: uploaded.map((item) => item.source?.id ?? item.id),
            artifact_refs: artifactRef
              ? [{ id: artifactRef.id, version: artifactRef.version }]
              : [],
            research_scope: "auto",
            retry_of_run_id: "",
            plan_only: planOnly,
          };
      let pending = pendingSubmission.current.get(id);
      if (
        pending &&
        pending.threadID === id &&
        pending.input.message !== input.message
      )
        throw new Error(
          t(
            "有一次提交结果未确认，请先重试原请求；新问题已保留为草稿。",
            "A previous submission is still unconfirmed. Please retry the original request first; your new message has been kept as a draft.",
          ),
        );
      if (!pending || pending.threadID !== id) {
        pending = {
          input: structuredClone(input),
          key: crypto.randomUUID(),
          threadID: id,
        };
        pendingSubmission.current.set(id, pending);
        setPendingRequest(true);
      } else {
        input = pending.input;
      }
      await api<Run>(`/api/v1/threads/${id}/runs`, "POST", input, {
        "Idempotency-Key": pending.key,
      });
      pendingSubmission.current.delete(id);
      setPendingRequest(false);
      setAttachments([]);
      setDrafts((current) => ({
        ...current,
        [draftKey]:
          current[draftKey] === input.message ? "" : current[draftKey],
        [id]: current[id] === input.message ? "" : current[id],
      }));
      setEvents([]);
      setLivenessByRun({});
      setSeededRunID("");
      setPlanOnly(false);
      setArtifactRef(undefined);
      messageCursorRef.current = "";
      viewCursor.current = "";
      setMessageCursor("");
      follows.current = true;
      await refreshThread(id);
      await loadThreads(currentWorkspace.current);
    } catch (error) {
      if (
        error instanceof APIError &&
        error.status > 0 &&
        error.status < 500
      ) {
        pendingSubmission.current.delete(currentThread.current);
        setPendingRequest(false);
      }
      setError(errorText(error));
    } finally {
      setBusy(false);
    }
  }

  async function sendStudioCommand(text: string, threadID?: string) {
    const scope = JSON.stringify([workspaceID, threadID]);
    const previous = studioSubmissions.current.get(scope);
    if (previous?.key && previous.message !== text) {
      throw new Error(t(
        "上次提交的结果仍待确认，请重试原指令。",
        "The previous submission is unconfirmed. Retry the original message.",
      ));
    }
    const submission = {
      message: text,
      key: previous?.key || crypto.randomUUID(),
      threadID: threadID ?? previous?.threadID,
    };
    studioSubmissions.current.set(scope, submission);
    const headers = { "Idempotency-Key": submission.key };
    try {
      if (!submission.threadID) {
        const created = await api<BootstrapReply>("/api/v1/bootstrap", "POST", {
          workspace_id: workspaceID,
          title: threadTitle(text),
        }, headers);
        submission.threadID = created.thread.id;
      }
      await api<Run>(
        `/api/v1/threads/${submission.threadID}/runs`,
        "POST",
        {
          message: text,
          targets: [],
          source_urls: [],
          source_ids: [],
          artifact_refs: [],
          research_scope: "auto",
          retry_of_run_id: "",
        } satisfies RunInput,
        headers,
      );
    } catch (failure) {
      if (failure instanceof APIError && failure.status >= 400 && failure.status < 500) {
        // Reuse a conversation already created for the rejected draft.
        if (!threadID && submission.threadID) submission.key = "";
        else studioSubmissions.current.delete(scope);
      }
      throw failure;
    }
    studioSubmissions.current.delete(scope);
    void loadThreads(workspaceID).catch(() => {});
    return submission.threadID;
  }
  async function stop() {
    if (!currentRun) return;
    try {
      await api(`/api/v1/runs/${currentRun.id}/cancel`, "POST", {});
      await refreshThread(threadID);
    } catch (error) {
      setError(errorText(error));
    }
  }
  async function resume(runID: string) {
    if (busy || active) return;
    setBusy(true);
    setError("");
    try {
      await api(`/api/v1/runs/${runID}/resume`, "POST", {});
      settledSteps.current.delete(runID);
      follows.current = true;
      messageCursorRef.current = "";
      viewCursor.current = "";
      setMessageCursor("");
      await refreshThread(threadID);
      await loadThreads(workspaceID);
    } catch (error) {
      setError(errorText(error));
    } finally {
      setBusy(false);
    }
  }
  async function retry(runID: string, stepID: string) {
    if (busy || active) return;
    setBusy(true);
    setError("");
    try {
      const identity = `${runID}/${stepID}`;
      const key = memberRetryKeys.current.get(identity) ?? crypto.randomUUID();
      memberRetryKeys.current.set(identity, key);
      await api(`/api/v1/runs/${runID}/retry`, "POST", { step_id: stepID }, { "Idempotency-Key": key });
      memberRetryKeys.current.delete(identity);
      settledSteps.current.delete(runID);
      follows.current = true;
      messageCursorRef.current = "";
      viewCursor.current = "";
      setMessageCursor("");
      await refreshThread(threadID);
      await loadThreads(workspaceID);
    } catch (error) {
      setError(errorText(error));
    } finally {
      setBusy(false);
    }
  }
  async function saveFeedback(value: string) {
    if (!artifact) return;
    try {
      const updated = await api<Artifact>(
        `/api/v1/artifacts/${artifact.id}/versions/${artifact.version}`,
        "PATCH",
        { feedback: value },
        { "If-Match": String(artifact.revision) },
      );
      setArtifact(updated);
      await refreshThread(threadID);
    } catch (error) {
      setError(errorText(error));
    }
  }
  const openSource = (value: Source | string) => {
    setTab("sources");
    setPanelOpen(true);
    const id = typeof value === "string" ? value : value.id;
    setSourceID(id);
    // The list only carries metadata; always read the captured body here.
    const generation = ++sourceGeneration.current;
    setSource(undefined);
    setSourceLoading(true);
    void api<Source>(`/api/v1/sources/${id}`)
      .then((loaded) => {
        if (generation === sourceGeneration.current) setSource(loaded);
      })
      .catch((error) => {
        if (generation === sourceGeneration.current) setError(errorText(error));
      })
      .finally(() => {
        if (generation === sourceGeneration.current) setSourceLoading(false);
      });
  };
  async function browseMessages(cursor: string) {
    if (!threadID || messagePaging) return;
    const previous = messageCursorRef.current;
    const latest = cursor === "";
    if (latest) follows.current = true;
    else follows.current = false;
    messageCursorRef.current = cursor;
    setMessageCursor(cursor);
    setMessagePaging(true);
    try {
      await refreshThread(threadID, cursor);
    } catch (error) {
      messageCursorRef.current = previous;
      setMessageCursor(previous);
      setError(errorText(error));
    } finally {
      setMessagePaging(false);
    }
  }
  const close = () => setModal(null);

  if (!ready)
    return (
      <main className={cx("bootstrap")}>
        <span className={cx("brand-mark")}>
          <BrandLogo size={32} />
        </span>
        <h1>Cocogem</h1>
        {error ? (
          <p role="alert" className={cx("error")}>
            {error}
            <br />
            {t("请确认本地服务仍在运行。", "Please make sure the local service is still running.")}
          </p>
        ) : (
          <p>{t("正在连接本地工作空间…", "Connecting to local workspace…")}</p>
        )}
      </main>
    );

  const messages = view?.messages.items ?? [];
  const hideWorkspaceSidebar =
    !!taskID || (!threadID && projectView !== "home");
  const studioView = !taskID && !threadID && projectView === "studio";
  return (
    <div className={cx("app-shell")}>
      <a
        className={cx("skip-link")}
        href={studioView ? "#studio-command" : hideWorkspaceSidebar ? "#workspace-content" : "#composer-input"}
      >
        {hideWorkspaceSidebar && !studioView
          ? t("跳到主要内容", "Skip to main content")
          : t("跳到输入框", "Skip to composer")}
      </a>
      <ProjectRail
        active={threadID ? "home" : taskID ? "tasks" : projectView}
        pendingPermissions={permissions.pending.length}
        onHome={() => navigate(workspaceID, "", true, "", "home")}
        onTasks={() => navigate(workspaceID, "", true, "", "tasks")}
        onUsage={() => navigate(workspaceID, "", true, "", "usage")}
        onStudio={() => navigate(workspaceID, "", true, "", "studio")}
        onSettings={() => setModal({ kind: "settings" })}
      />
      {!hideWorkspaceSidebar && (
        <Sidebar
          open={navOpen}
          close={() => setNavOpen(false)}
          workspaces={workspaces}
          workspaceID={workspaceID}
          workspace={workspace}
          threads={threads}
          threadID={threadID}
          onWorkspace={(id) => navigate(id)}
          onHome={() => navigate(workspaceID, "", true, "", "home")}
          onThread={(id) => navigate(workspaceID, id)}
          onNewThread={() => setModal({ kind: "thread" })}
          onEditThread={(thread) => setModal({ kind: "edit-thread", thread })}
          onRenameThread={(thread) => setModal({ kind: "rename-thread", thread })}
          onDeleteThread={(thread) => void trashThread(thread)}
          onCreateWorkspace={() => setModal({ kind: "workspace" })}
          onEditWorkspace={() => setModal({ kind: "edit-workspace" })}
        />
      )}
      <div
        className={cx(`backdrop ${navOpen || panelOpen ? "open" : ""}`)}
        aria-hidden="true"
        onClick={() => {
          setNavOpen(false);
          setPanelOpen(false);
        }}
      />
      <section className={cx("workspace-main")}>
        {!studioView && (
        <header className={cx("topbar")}>
          {!hideWorkspaceSidebar && (
            <button
              className={cx("icon-button mobile-only")}
              aria-label={t("打开导航", "Open navigation")}
              aria-expanded={navOpen}
              onClick={() => setNavOpen(true)}
            >
              <Icon name="menu" size={20} />
            </button>
          )}
          <div className={cx("breadcrumb")}>
            {view ? (
              <>
                <span>
                  {workspace?.name} / {t("协作会话", "Conversation")}
                </span>
                <h1>{view.thread.title}</h1>
              </>
            ) : (
              <strong>
                {projectView === "tasks"
                  ? t("任务清单", "Tasks")
                  : projectView === "usage"
                    ? t("Tokens 用量", "Token usage")
                    : projectView === "studio"
                      ? t("猫猫研发室", "Cat Studio")
                      : workspace?.name ?? "Cocogem"}
              </strong>
            )}
          </div>
          <div className={cx("top-actions")}>
            {!taskID && !threadID && projectView === "tasks" && (
              <div ref={setTaskViewSwitchTarget} />
            )}
            {view?.thread.task_id && (
              <button
                className={cx("ghost desktop-only")}
                aria-label={t("任务详情", "Task details")}
                onClick={() =>
                  navigate(workspaceID, "", true, view.thread.task_id)
                }
              >
                {t("任务详情", "Task details")}
              </button>
            )}
            {threadID && (
              <button
                className={cx("icon-button")}
                aria-label={t("会话设置", "Conversation settings")}
                title={t("会话设置", "Conversation settings")}
                onClick={() => setModal({ kind: "edit-thread" })}
              >
                <Icon name="settings" size={18} />
              </button>
            )}
            {!hideWorkspaceSidebar && (
              <>
                <button
                  className={cx("ghost desktop-only")}
                  onClick={() => setModal({ kind: "agents" })}
                  disabled={!workspace}
                  aria-label={t(
                    `成员 ${agents.length}`,
                    `Members ${agents.length}`,
                  )}
                >
                  <span className={cx("avatar-stack")}>
                    {agents.slice(0, 4).map((agent) => (
                      <Avatar
                        key={agent.id}
                        name={agent.display_name}
                        avatar={agent.avatar}
                        executor={agent.executor}
                        small
                      />
                    ))}
                  </span>
                  {t(
                    `${agents.length} 位成员`,
                    `${agents.length} member${agents.length === 1 ? "" : "s"}`,
                  )}
                </button>
                {activeCandidates.length > 0 && (
                  <button
                    type="button"
                    className={cx("changes-trigger")}
                    id="changes-toggle"
                    data-active={panelOpen && tab === "changes" ? "true" : undefined}
                    aria-label={
                      panelOpen && tab === "changes"
                        ? t("收起变更面板", "Close changes panel")
                        : t("查看变更文件", "View changed files")
                    }
                    aria-expanded={panelOpen && tab === "changes"}
                    aria-controls="collaboration-panel"
                    onClick={() => {
                      if (panelOpen && tab === "changes") {
                        setPanelOpen(false);
                      } else {
                        setTab("changes");
                        setPanelOpen(true);
                      }
                    }}
                  >
                    <span
                      className={cx("changes-trigger-dot")}
                      data-tone={pendingCandidateTone}
                      aria-hidden="true"
                    />
                    <Icon name="diff" size={14} />
                    <span>{t("变更", "Changes")}</span>
                    <span className={cx("changes-trigger-count")}>
                      {pendingChangedFiles || activeCandidates.length}
                    </span>
                  </button>
                )}
                <button
                  className={cx("ghost panel-toggle")}
                  id="context-toggle"
                  aria-label={
                    panelOpen
                      ? t("收起协作面板", "Close collaboration panel")
                      : t("打开协作面板", "Open collaboration panel")
                  }
                  aria-expanded={panelOpen}
                  aria-controls="collaboration-panel"
                  onClick={() => setPanelOpen((current) => !current)}
                >
                  <Icon name="panel" size={16} />
                  <span>{t("协作", "Deliverables")}</span>
                </button>
              </>
            )}
          </div>
        </header>
        )}
        {error && hideWorkspaceSidebar && (
          <div role="alert" className={cx("error-banner")}>
            <span>{error}</span>
            <button
              className={cx("icon-button small")}
              aria-label={t("关闭错误提示", "Dismiss error")}
              onClick={() => setError("")}
            >
              <Icon name="close" size={14} />
            </button>
          </div>
        )}
        <div className={cx("workspace-columns")}>
          <main className={cx("conversation")} id="workspace-content" tabIndex={-1}>
            <div className={cx("timeline-wrap")}>
              <div
                className={cx("timeline")}
                data-testid="conversation-timeline"
                data-view={
                  !taskID && !threadID && projectView === "studio"
                    ? "studio"
                    : undefined
                }
                ref={timeline}
                onScroll={(event) => {
                  const el = event.currentTarget;
                  follows.current =
                    el.scrollHeight - el.scrollTop - el.clientHeight < 80;
                  if (follows.current) setNewMessages(false);
                }}
              >
                {taskID ? (
                  <TaskDetail
                    taskID={taskID}
                    agents={agents}
                    globalAgents={globalAgents}
                    workspaceName={workspace?.name}
                    autoApplyOnAccept={settings?.auto_apply_on_accept ?? true}
                    autoCommitOnAccept={settings?.auto_commit_on_accept ?? true}
                    onOpenThread={(id) => navigate(workspaceID, id)}
                    onOpenTask={(id) => navigate(workspaceID, "", true, id)}
                    onBack={() => navigate(workspaceID, "", true, "", "tasks")}
                    onOpenArtifact={(selected) => {
                      setArtifact(selected);
                      setModal({ kind: "artifact" });
                    }}
                  />
                ) : (
                  !threadID &&
                  (projectView === "tasks" ? (
                    <TaskBoardPage
                      viewSwitchTarget={taskViewSwitchTarget}
                      onOpenThread={(ws, id) => navigate(ws, id)}
                      onOpenTask={(workspaceID, taskID) =>
                        navigate(workspaceID, "", true, taskID)
                      }
                    />
                  ) : projectView === "usage" ? (
                    <UsagePage
                      onOpenThread={(ws, id) => navigate(ws, id)}
                      onOpenTask={(ws, id) => navigate(ws, "", true, id)}
                    />
                  ) : projectView === "studio" ? (
                    <StudioPage
                      key={workspaceID}
                      workspaces={workspaces}
                      workspaceID={workspaceID}
                      onWorkspace={(id) => navigate(id, "", true, "", "studio")}
                      onOpenThread={(ws, id) => navigate(ws, id)}
                      onDispatch={sendStudioCommand}
                    />
                  ) : workspace ? (
                    <ProjectHome
                      workspace={workspace}
                      members={available.length}
                      onCreate={() => setModal({ kind: "workspace" })}
                      onPick={(sample) => {
                        updateDraft(sample);
                        document.getElementById("composer-input")?.focus();
                      }}
                      onOpenTasks={() =>
                        navigate(workspace.id, "", true, "", "tasks")
                      }
                      onEditWorkspace={() =>
                        setModal({ kind: "edit-workspace" })
                      }
                    />
                  ) : (
                    <Welcome
                      members={available.length}
                      onCreate={() => setModal({ kind: "workspace" })}
                      onPick={(sample) => {
                        updateDraft(sample);
                        document.getElementById("composer-input")?.focus();
                      }}
                    />
                  ))
                )}
                <div className={cx("timeline-inner")}>
                  {view?.thread && <div className={cx("conversation-task-bar")}>
                    {view.thread.task_id ? <ConversationTask taskID={view.thread.task_id} refreshKey={`${runs.map((run) => `${run.id}:${run.status}`).join("|")}|p:${permissions.pending.length}|q:${view.open_questions?.length ?? 0}`} hasOpenQuestions={Boolean(view.open_questions?.length)} onQuestionSync={() => void refreshThread(view.thread.id)} onAdjustBudget={() => { if (view.thread.task_id) setModal({ kind: "task-budget", taskID: view.thread.task_id }); }} onOpen={() => navigate(workspaceID, "", true, view.thread.task_id)} /> : <button className={cx("small")} disabled={runs.some((run) => !terminal(run.status))} onClick={() => setTaskConversion(true)}>{t("转为任务", "Convert to task")}</button>}
                  </div>}
                  {view && (messageCursor || view.messages.next_cursor) && (
                    <div
                      className={cx("timeline-paging")}
                      role="group"
                      aria-label={t("消息分页", "Message pagination")}
                    >
                      {messageCursor && (
                        <button
                          type="button"
                          className={cx("ghost small")}
                          disabled={messagePaging}
                          onClick={() => void browseMessages("")}
                        >
                          {t("回到最新消息", "Back to latest messages")}
                        </button>
                      )}
                      {view.messages.next_cursor && (
                        <button
                          type="button"
                          className={cx("ghost small")}
                          disabled={messagePaging}
                          onClick={() =>
                            void browseMessages(view.messages.next_cursor)
                          }
                        >
                          {t("加载更早的消息", "Load earlier messages")}
                        </button>
                      )}
                      {messagePaging && (
                        <small className={cx("muted")} role="status">
                          {t("正在加载消息…", "Loading messages…")}
                        </small>
                      )}
                    </div>
                  )}
                  {turns.map((turn, index) => {
                    // Each turn receives its own events so parallel and
                    // retried runs never share one global "latest tool" line.
                    const inspected = turn.runs.find(
                      (run) => run.id === inspectedRun?.id,
                    );
                    const retries = turn.runs.slice(1).map((run) => ({
                      run,
                      steps: stepsByRun[run.id],
                      attempts: attemptsByRun[run.id],
                    }));
                    return (
                      <RunSegment
                        key={turn.root.id}
                        run={turn.root}
                        retries={retries}
                        retryableSteps={outstandingStepFailures(
                          turn.runs,
                          stepsByRun,
                        )}
                        index={index + 1}
                        steps={stepsByRun[turn.root.id]}
                        attempts={attemptsByRun[turn.root.id]}
                        messages={messages}
                        sources={view?.sources ?? []}
                        artifacts={artifacts}
                        members={agents}
                        connection={inspected ? connection : ""}
                        liveness={inspected ? latestLiveness : undefined}
                        events={inspected ? events : undefined}
                        latest={turn.runs.some(
                          (run) => run.id === currentRun?.id,
                        )}
                        busy={busy || active}
                        onSnapshot={() =>
                          setModal({
                            kind: "snapshot",
                            run: turn.runs.at(-1) ?? turn.root,
                          })
                        }
                        onRetry={(runID, stepID) =>
                          void retry(runID, stepID)
                        }
                        onResume={(runID) => void resume(runID)}
                        onRefresh={() =>
                          void refreshThread(threadID).catch((error) =>
                            setError(errorText(error)),
                          )
                        }
                        onSource={openSource}
                        onArtifact={(selected) => {
                          setArtifact(selected);
                          setModal({ kind: "artifact" });
                        }}
                        onOpenFile={(ref) =>
                          setModal({
                            kind: "file-viewer",
                            threadID: turn.root.thread_id || threadID,
                            path: ref.path,
                            startLine: ref.startLine,
                            endLine: ref.endLine,
                            initialTab: ref.tab,
                          })
                        }
                        onOpenImage={(preview) =>
                          setModal({
                            kind: "image-lightbox",
                            src: preview.src,
                            title: preview.title,
                            downloadUrl: preview.downloadUrl,
                          })
                        }
                        permissionSlot={(prompt) => (
                          <PermissionDecision
                            key={prompt.requestID || prompt.activityKey}
                            prompt={prompt}
                            request={permissionRequestFor(prompt.requestID)}
                            onDecide={(decision, grantScope) =>
                              decidePermission(prompt.requestID, decision, grantScope)
                            }
                          />
                        )}
                        onAdjustTaskBudget={(budgetTaskID, highlight) =>
                          setModal({
                            kind: "task-budget",
                            taskID: budgetTaskID,
                            highlight,
                          })
                        }
                        onOpenCollaborationSettings={() =>
                          setModal({ kind: "settings", tab: "collaboration" })
                        }
                      />
                    );
                  })}
                </div>
              </div>
              {newMessages && (
                <button
                  className={cx("new-messages small")}
                  onClick={() => {
                    follows.current = true;
                    if (timeline.current)
                      timeline.current.scrollTop =
                        timeline.current.scrollHeight;
                    setNewMessages(false);
                  }}
                >
                  <Icon name="down" size={14} /> {t("有新消息", "New messages")}
                </button>
              )}
            </div>
            {!taskID &&
              (threadID || projectView === "home") &&
              permissions.pending.length > 0 && (
                <PermissionQueue
                  items={permissions.pending}
                  visible={permissions.visible}
                  onDecide={decidePermission}
                  onDismiss={() => {
                    if (permissions.visible) permissions.dismiss(permissions.visible.id);
                  }}
                  onRestore={permissions.restore}
                />
              )}
            {!taskID &&
              threadID &&
              (view?.open_questions?.length ?? 0) > 0 && (
                <QuestionPromptCard
                  questions={view?.open_questions ?? []}
                  threadID={threadID}
                  onOpenFile={(ref) =>
                    setModal({
                      kind: "file-viewer",
                      threadID,
                      path: ref.path,
                      startLine: ref.startLine,
                      endLine: ref.endLine,
                      initialTab: ref.tab,
                    })
                  }
                  onOpenImage={(preview) =>
                    setModal({
                      kind: "image-lightbox",
                      src: preview.src,
                      title: preview.title,
                      downloadUrl: preview.downloadUrl,
                    })
                  }
                  onAnswered={async () => {
                    await Promise.all([
                      refreshThread(threadID),
                      loadThreads(workspaceID),
                    ]);
                  }}
                />
              )}
            {!taskID && threadID && candidateNotice && (
              <div className={cx("candidate-notice")} role="status">
                <span>{candidateNotice}</span>
                <button
                  type="button"
                  className={cx("ghost small")}
                  onClick={() => setCandidateNotice("")}
                >
                  {t("关闭", "Dismiss")}
                </button>
              </div>
            )}
            {!taskID && (threadID || projectView === "home") && (
              <Composer
              agents={threadID ? threadMembers : available}
              allAgents={agents}
              draft={draft}
              setDraft={updateDraft}
              artifactRef={artifactRef}
              clearArtifactRef={() => setArtifactRef(undefined)}
              attachments={attachments}
              uploading={uploading}
              onAttach={attach}
              onRemoveAttachment={(id) => {
                setAttachments((current) =>
                  current.filter((item) => item.id !== id),
                );
                const removed = attachments.find((item) => item.id === id);
                if (removed?.source) {
                  void api(
                    `/api/v1/sources/${removed.source.id}`,
                    "DELETE",
                  ).catch((failure) => setError(errorText(failure)));
                }
              }}
              coordinator={coordinator}
              // The global permission is the only truth; a workspace value is
              // inert audit data and must never drive the Composer.
              executionMode={globalSettings.loading && !settings ? undefined : mode}
              onExecutionModeChange={changeExecutionMode}
              planOnly={planOnly}
              onPlanOnlyChange={setPlanOnly}
              error={error}
              onDismissError={() => setError("")}
              // One notice per accepted user turn; retries inside that turn
              // share the root id and never persist a "shown" flag.
              failureNoticeID={!active && memberFailures.length ? latestTurnRunID(runs) : undefined}
              failedSteps={memberFailures.map(({ step }) => step)}
              onRetryMember={(stepID) => { const failure = memberFailures.find(({ step }) => step.id === stepID); if (failure) void retry(failure.runID, stepID); }}
              active={!!active}
              canceling={currentRun?.status === "canceling"}
              busy={busy}
              disabled={false}
              pending={
                <>
                  {steeringReceipt && (
                    <p className={cx("notice")} role="status">
                      {steeringReceipt}
                    </p>
                  )}
                  {pendingRequest && (
                    <p className={cx("notice")} role="status">
                      {t("上次提交等待确认。", "Previous submission awaiting confirmation.")}
                      <button
                        type="button"
                        className={cx("small")}
                        disabled={busy}
                        onClick={() =>
                          void send(
                            pendingSubmission.current.get(threadID)?.input,
                          )
                        }
                      >
                        {t("重试原请求", "Retry original request")}
                      </button>
                    </p>
                  )}
                </>
              }
                onSend={() => void send()}
                onStop={() => void stop()}
              />
            )}
          </main>
          <ContextPanel
            open={panelOpen}
            close={() => {
              setPanelOpen(false);
              document.getElementById("context-toggle")?.focus();
            }}
            tab={tab}
            setTab={setTab}
            sources={view?.sources ?? []}
            source={source}
            sourceID={sourceID}
            sourceLoading={sourceLoading}
            onSource={openSource}
            onOpenFile={(ref) =>
              setModal({
                kind: "file-viewer",
                threadID,
                path: ref.path,
                startLine: ref.startLine,
                endLine: ref.endLine,
                initialTab: ref.tab,
              })
            }
            onOpenImage={(preview) =>
              setModal({
                kind: "image-lightbox",
                src: preview.src,
                title: preview.title,
                downloadUrl: preview.downloadUrl,
              })
            }
            artifacts={artifacts}
            onArtifact={(item) => {
              setArtifact(item);
              setModal({ kind: "artifact" });
            }}
            candidates={activeCandidates}
            candidateLocked={!!active || busy}
            onApplyCandidate={async (item) => {
              await applyCandidate(threadID, item.execution.id);
              const count = item.verification.changed_paths?.length ?? 0;
              setCandidateNotice(
                count > 0
                  ? t(
                      `已将 ${count} 个变更文件应用到项目目录。`,
                      `Applied ${count} changed file(s) to the project directory.`,
                    )
                  : t(
                      "已将候选变更应用到项目目录。",
                      "Applied candidate changes to the project directory.",
                    ),
              );
              // The server settled this candidate; drop it locally before a
              // quiet refresh so a slow reload never re-offers applied work.
              const willBeEmpty =
                candidates.filter(
                  (entry) => entry.execution.id !== item.execution.id,
                ).length === 0;
              setCandidates((current) =>
                current.filter(
                  (entry) => entry.execution.id !== item.execution.id,
                ),
              );
              if (willBeEmpty && tab === "changes") {
                if ((view?.sources ?? []).length === 0 && artifacts.length === 0) {
                  setPanelOpen(false);
                }
                setTab(artifacts.length > 0 ? "artifacts" : "sources");
              }
              void refreshThread(threadID).catch((error) =>
                setError(errorText(error)),
              );
            }}
            onDiscardCandidate={async (item) => {
              await discardCandidate(threadID, item.execution.id);
              setCandidateNotice(
                t(
                  "已丢弃候选变更，项目目录保持不变。",
                  "Discarded candidate changes; your project directory is unchanged.",
                ),
              );
              const willBeEmpty =
                candidates.filter(
                  (entry) => entry.execution.id !== item.execution.id,
                ).length === 0;
              setCandidates((current) =>
                current.filter(
                  (entry) => entry.execution.id !== item.execution.id,
                ),
              );
              if (willBeEmpty && tab === "changes") {
                if ((view?.sources ?? []).length === 0 && artifacts.length === 0) {
                  setPanelOpen(false);
                }
                setTab(artifacts.length > 0 ? "artifacts" : "sources");
              }
              void refreshThread(threadID).catch((error) =>
                setError(errorText(error)),
              );
            }}
            onDiffCandidate={(item) => candidateDiff(threadID, item.execution.id)}
            onExportCandidateBranch={(item) =>
              exportCandidateBranch(threadID, item.execution.id)
            }
          />
        </div>
      </section>
      {taskConversion && view && workspace && <Modal title={t("转为任务", "Convert to Task")} close={() => setTaskConversion(false)}><TaskCreateForm workspaces={{ [workspace.id]: workspace.name }} workspaceID={workspace.id} threadID={view.thread.id} initialGoal={view.messages.items.filter((message) => message.role === "user").at(-1)?.content || view.thread.title} onCancel={() => setTaskConversion(false)} onCreated={(task, run) => { setTaskConversion(false); if (run) navigate(task.task.workspace_id, run.thread_id); else { void refreshThread(view.thread.id); } }} /></Modal>}
      <AppModals
        modal={modal}
        setModal={setModal}
        close={close}
        system={system}
        setSystem={setSystem}
        workspace={workspace}
        workspaceID={workspaceID}
        agents={agents}
        globalAgents={globalAgents}
        view={view}
        settings={settings}
        setSettings={setSettings}
        saveSettings={(value) => patchSettings(value)}
        executionMode={mode}
        onExecutionModeChange={changeExecutionMode}
        permissionLoading={globalSettings.loading}
        permissionError={globalSettings.error}
        permissionThreadID={threadID}
        permissionThreadTitle={view?.thread.title}
        artifact={artifact}
        threads={threads}
        lock={lock}
        navigate={navigate}
        loadSpaces={loadSpaces}
        loadMembers={loadMembers}
        loadThreads={loadThreads}
        loadGlobalAgents={loadGlobalAgents}
        setView={setView}
        setArtifactRef={setArtifactRef}
        setPanelOpen={setPanelOpen}
        setError={setError}
        openSource={openSource}
        saveFeedback={saveFeedback}
        appearance={appearance}
        onAppearance={changeAppearance}
      />
    </div>
  );
}

/**
 * The conversation's task capsule. It refreshes immediately whenever this
 * conversation's SSE run state changes, and keeps a slow fallback so a change
 * made in another window still lands without a manual reload.
 */
function ConversationTask({ taskID, refreshKey = "", hasOpenQuestions = false, onQuestionSync, onAdjustBudget, onOpen }: { taskID: string; refreshKey?: string; hasOpenQuestions?: boolean; onQuestionSync?: () => void; onAdjustBudget?: () => void; onOpen: () => void }) {
  useLanguage();
  const [task, setTask] = useState<ProjectTaskView>();
  const [error, setError] = useState("");
  const [popoverOpen, setPopoverOpen] = useState(false);
  useEffect(() => {
    let canceled = false;
    const load = () => {
      void api<ProjectTaskView>(`/api/v1/tasks/${taskID}`).then((value) => {
        if (canceled) return;
        setTask(value);
        setError("");
        if (value.task.waiting_reason === "question" && !hasOpenQuestions) {
          onQuestionSync?.();
        }
      }).catch((failure) => { if (!canceled) setError(errorText(failure)); });
    };
    load();
    const timer = window.setInterval(load, 30000);
    return () => { canceled = true; window.clearInterval(timer); };
  }, [taskID, refreshKey, hasOpenQuestions, onQuestionSync]);
  if (error) {
    return (
      <span className={cx("notice")} role="status">
        {t("关联任务状态暂不可用", "Linked task status temporarily unavailable")}
      </span>
    );
  }
  const meta = task ? taskFocusMeta(task) : undefined;
  return (
    <span style={{ position: "relative", display: "inline-flex", alignItems: "center", gap: "4px" }}>
      <button className={cx("ghost small")} onClick={onOpen}>
        {task && meta
          ? `${taskTitle(task)} · ${meta.label}`
          : t("关联任务", "Linked task")}{" "}
        <span>{t("查看任务 →", "View task →")}</span>
      </button>
      {task && meta && (
        <button
          type="button"
          className={cx("ghost small")}
          aria-expanded={popoverOpen}
          aria-label={t("展开关联任务摘要", "Toggle linked task summary")}
          title={t("查看关联任务摘要", "View linked task summary")}
          onClick={() => setPopoverOpen((open) => !open)}
        >
          {popoverOpen ? "▴" : "▾"}
        </button>
      )}
      {popoverOpen && task && meta && (
        <div
          role="dialog"
          aria-label={t("关联任务摘要", "Linked task summary")}
          style={{
            position: "absolute",
            top: "calc(100% + 6px)",
            right: 0,
            zIndex: 40,
            width: "280px",
            padding: "12px",
            borderRadius: "10px",
            border: "1px solid var(--border)",
            background: "var(--surface)",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.12)",
            display: "grid",
            gap: "6px",
            fontSize: "12px",
          }}
        >
          <strong>{taskTitle(task)}</strong>
          <div>{t(`状态：${meta.label}`, `Status: ${meta.label}`)}</div>
          <div>{t(`当前：${meta.current}`, `Current: ${meta.current}`)}</div>
          <div>{t(`下一步：${meta.next}`, `Next: ${meta.next}`)}</div>
          <div style={{ display: "flex", gap: "8px", marginTop: "4px", flexWrap: "wrap" }}>
            {meta.phase === "waiting_budget" && onAdjustBudget && (
              <button
                type="button"
                className={cx("primary small")}
                onClick={() => {
                  setPopoverOpen(false);
                  onAdjustBudget();
                }}
              >
                {t("调整预算", "Adjust budget")}
              </button>
            )}
            <button
              type="button"
              className={cx(
                meta.phase === "waiting_budget" && onAdjustBudget
                  ? "ghost small"
                  : "primary small",
              )}
              onClick={() => {
                setPopoverOpen(false);
                onOpen();
              }}
            >
              {meta.phase === "review" || meta.phase === "needs_revalidation"
                ? t("去验收", "Review")
                : t("查看详情", "View details")}
            </button>
            <button
              type="button"
              className={cx("ghost small")}
              onClick={() => setPopoverOpen(false)}
            >
              {t("关闭", "Close")}
            </button>
          </div>
        </div>
      )}
    </span>
  );
}
