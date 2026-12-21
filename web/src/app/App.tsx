import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  APIError,
  setCSRF,
  terminal,
  loadThreadPage,
  uploadSource,
  threadCandidates,
  applyCandidate,
  discardCandidate,
  candidateDiff,
  exportCandidateBranch,
  bootstrapWorkspace,
  cancelRun,
  createThread as createWorkspaceThread,
  deleteSourceImport,
  deleteThread,
  getRun,
  getSource,
  getSystem,
  listGlobalAgents,
  listThreadArtifacts,
  listWorkspaceAgents,
  listWorkspaces,
  listWorkspaceThreads,
  logoutSession,
  resumeRun,
  retryRunStep,
  submitTaskInbox,
  submitThreadRun,
  updateArtifactFeedback,
  type Agent,
  type Artifact,
  type Attempt,
  type CandidateView,
  type Event,
  type RunInput,
  type Settings,
  type Source,
  type SourceImport,
  type Step,
  type System,
  type Thread,
  type ThreadView,
  type Workspace,
} from "../api/client";
import { AuthScreen } from "../features/settings/AuthScreen";
import {
  getWorkspaceLearningSettings,
  updateWorkspaceLearningSettings,
} from "../api/memories";
import { MemoryContext } from "../features/memory/MemoryContext";
import { LearningPage } from "../features/learning/LearningPage";
import type { Appearance } from "../components/ui/AppearanceSelect";
import { BrandLogo } from "../components/ui/BrandLogo";
import {
  Composer,
  type ComposerAttachment,
} from "../features/conversation/Composer";
import {
  ContextPanel,
  type PanelTab,
} from "../features/conversation/ContextPanel";
import { Icon } from "../components/ui/Icon";
import { QuestionPromptCard } from "../features/conversation/QuestionPromptCard";
import { ProjectHome } from "../features/workspace/ProjectHome";
import {
  ProjectRail,
  type ProjectView,
} from "../features/workspace/ProjectRail";
import { PHONE_QUERY, useMedia } from "../lib/media";
import { WorkspaceTopbar } from "../features/workspace/WorkspaceTopbar";
import { StudioPage } from "../features/studio/StudioPage";
import { TaskBoardPage } from "../features/tasks/TaskBoardPage";
import { UsagePage } from "../features/usage/UsagePage";
import { TaskDetail } from "../features/tasks/TaskDetail";
import { TaskCreateForm } from "../features/tasks/TaskCreateForm";
import { Modal } from "../components/ui/Modal";
import { failedMemberRetries, latestTurnRunID, runTurns } from "../lib/retry";
import {
  GOD_PERSPECTIVE,
  filterByPerspective,
  visibleInPerspective,
  type Perspective,
} from "../lib/visibility";
import { Sidebar } from "../features/workspace/Sidebar";
import { Welcome } from "../features/workspace/Welcome";
import {
  mergeArtifacts,
  mergeAttempt,
  mergeByID,
  mergeStep,
  mergeThreadView,
  withRunWarnings,
} from "./merge";
import { AppModals, type ModalState } from "./AppModals";
import type { MediaPreview } from "../lib/fileRefs";
import {
  submitPermissionDecision,
  usePermissionRequests,
  type PermissionGrantScope,
} from "../features/permissions/PermissionDecision";
import { PermissionQueue } from "../features/permissions/PermissionQueue";
import permissionStyles from "../styles/permission-decision.module.css";
import {
  executionModeOf,
  useGlobalSettings,
} from "../features/settings/useGlobalSettings";
import { ConversationTimeline } from "../features/conversation/ConversationTimeline";
import { useRunStream } from "../features/conversation/useRunStream";
import { t, useLanguage } from "../lib/i18n";
import { useUnhandledRejection } from "./useUnhandledRejection";
import {
  conversationCoordinator,
  errorText,
  mergeAttemptLiveness,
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
        : viewParam === "learning"
          ? "learning"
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
        const info = await getSystem();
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
        await new Promise((resolve) =>
          setTimeout(resolve, 300 * (attempt + 1)),
        );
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
        await logoutSession();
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
  const {
    settings,
    apply: applySettings,
    patch: patchSettings,
  } = globalSettings;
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
  const [lightbox, setLightbox] = useState<MediaPreview | null>(null);
  const openMedia = useCallback((preview: MediaPreview) => {
    setLightbox(preview);
  }, []);
  const closeLightbox = useCallback(() => {
    setLightbox(null);
  }, []);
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
  const phone = useMedia(PHONE_QUERY);
  const [panelOpen, setPanelOpen] = useState(false);
  // Live streaming waits until the current run's recent window is seeded.
  const [seededRunID, setSeededRunID] = useState("");
  const timeline = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (!threadID && !taskID && timeline.current) {
      timeline.current.scrollTop = 0;
    }
  }, [threadID, taskID, projectView, workspaceID]);
  useEffect(() => {
    // Global surfaces (tasks, token usage) do not share the workspace drawer
    // or conversation panel.
    if (taskID || (!threadID && projectView !== "home")) {
      setNavOpen(false);
      setPanelOpen(false);
      setLightbox(null);
    }
  }, [taskID, threadID, projectView]);
  const activeCandidates = !taskID && threadID ? candidates : [];
  const pendingChangedFiles = activeCandidates.reduce(
    (sum, item) => sum + (item.verification.changed_paths?.length ?? 0),
    0,
  );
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
  const livenessClearedAt = useRef<Record<string, Map<string, number>>>({});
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
  const [learningSettingsByWorkspace, setLearningSettingsByWorkspace] =
    useState<
      Record<
        string,
        {
          memory_enabled: boolean;
          reflection_enabled: boolean;
          reflection_daily_budget: number;
        }
      >
    >({});
  useEffect(() => {
    const id = workspace?.id;
    if (!id) return;
    let live = true;
    getWorkspaceLearningSettings(id)
      .then((result) => {
        if (!live) return;
        setLearningSettingsByWorkspace((current) => ({
          ...current,
          [id]: {
            memory_enabled: !!result.memory_enabled,
            reflection_enabled: !!result.reflection_enabled,
            reflection_daily_budget: result.reflection_daily_budget ?? 6,
          },
        }));
      })
      .catch(() => {
        if (!live) return;
        setLearningSettingsByWorkspace((current) =>
          id in current
            ? current
            : {
                ...current,
                [id]: {
                  memory_enabled: false,
                  reflection_enabled: false,
                  reflection_daily_budget: 6,
                },
              },
        );
      });
    return () => {
      live = false;
    };
  }, [workspace?.id]);
  const activeLearningSettings = workspace
    ? (learningSettingsByWorkspace[workspace.id] ?? {
        memory_enabled: false,
        reflection_enabled: false,
        reflection_daily_budget: 6,
      })
    : {
        memory_enabled: false,
        reflection_enabled: false,
        reflection_daily_budget: 6,
      };
  const memoryEnabled = activeLearningSettings.memory_enabled;
  const setLearningSettings = useCallback(
    async (next: {
      memory_enabled: boolean;
      reflection_enabled: boolean;
      reflection_daily_budget: number;
    }) => {
      const id = workspace?.id;
      if (!id) return;
      const result = await updateWorkspaceLearningSettings(id, next);
      setLearningSettingsByWorkspace((current) => ({
        ...current,
        [id]: {
          memory_enabled: !!result.memory_enabled,
          reflection_enabled: !!result.reflection_enabled,
          reflection_daily_budget: result.reflection_daily_budget ?? 6,
        },
      }));
    },
    [workspace?.id],
  );
  const setMemoryEnabled = useCallback(
    async (enabled: boolean) => {
      await setLearningSettings({
        ...activeLearningSettings,
        memory_enabled: enabled,
      });
    },
    [activeLearningSettings, setLearningSettings],
  );
  const navigateRef = useRef<
    (ws: string, th?: string, push?: boolean, task?: string, view?: ProjectView) => void
  >(() => {});
  const memoryProject = useMemo(
    () =>
      workspace
        ? {
            workspace,
            workspaces,
            members: agents.filter(
              (item) =>
                !item.disabled &&
                item.membership?.enabled !== false &&
                (item.membership?.workspace_id || item.workspace_id) ===
                  workspace.id,
            ),
            memoryEnabled,
            setMemoryEnabled,
            reflectionEnabled: activeLearningSettings.reflection_enabled,
            reflectionDailyBudget:
              activeLearningSettings.reflection_daily_budget,
            setLearningSettings,
            onOpenLearning: () => {
              setModal(null);
              navigateRef.current(workspace.id, "", true, "", "learning");
            },
          }
        : undefined,
    [
      workspace,
      workspaces,
      agents,
      memoryEnabled,
      setMemoryEnabled,
      activeLearningSettings,
      setLearningSettings,
    ],
  );
  const runs = view?.runs ?? [];
  const currentRun = runs.at(-1);
  const turns = useMemo(() => runTurns(runs), [runs]);
  const memberFailures = useMemo(
    () => failedMemberRetries(runs, stepsByRun),
    [runs, stepsByRun],
  );
  // Tool activity belongs to each run's own reply, so the live window is kept
  // for the run that is currently streaming (the latest one).
  const inspectedRun = currentRun;
  const latestLiveness = inspectedRun
    ? livenessByRun[inspectedRun.id]
    : undefined;
  // Pending tool authorizations are read from the server, never inferred from
  // the bounded live event window (a refresh must still find the blocked call).
  const permissions = usePermissionRequests(threadID, currentRun);
  const pendingStepIDs = useMemo(
    () =>
      permissions.pending.length
        ? new Set(permissions.pending.map((item) => item.step_id))
        : undefined,
    [permissions.pending],
  );
  const decidePermission = useCallback(
    async (
      requestID: string,
      decision: "allow_once" | "allow_conversation" | "deny",
      grantScope?: PermissionGrantScope,
    ) => {
      const request = permissions.pending.find((item) => item.id === requestID);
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
  const [perspective, setPerspective] = useState<Perspective>(GOD_PERSPECTIVE);
  const [privateMode, setPrivateMode] = useState(false);
  const [privateVisibleTo, setPrivateVisibleTo] = useState<string[]>([]);
  useEffect(() => {
    setPerspective(GOD_PERSPECTIVE);
    setPrivateMode(false);
    setPrivateVisibleTo([]);
  }, [workspaceID, threadID]);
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
  const scrollTimeline = useCallback((edge: "top" | "bottom") => {
    const el = timeline.current;
    if (!el) return;
    const reduced =
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const top = edge === "top" ? 0 : el.scrollHeight;
    follows.current = edge === "bottom";
    if (edge === "bottom") setNewMessages(false);
    if (typeof el.scrollTo === "function") {
      el.scrollTo({ top, behavior: reduced ? "auto" : "smooth" });
    } else {
      el.scrollTop = top;
    }
  }, []);
  const composerAgents = threadID ? threadMembers : available;
  const composerAgentKey = composerAgents.map((agent) => agent.id).join(",");
  useEffect(() => {
    if (threadID && !view) return;
    const allowedIDs = new Set(
      composerAgentKey ? composerAgentKey.split(",") : [],
    );
    setPrivateVisibleTo((current) => {
      const pruned = current.filter((id) => allowedIDs.has(id));
      return pruned.length === current.length ? current : pruned;
    });
  }, [composerAgentKey, threadID, view]);
  useEffect(() => {
    if (
      perspective.kind === "member" &&
      agents.length > 0 &&
      !agents.some((agent) => agent.id === perspective.memberId)
    ) {
      setPerspective(GOD_PERSPECTIVE);
    }
  }, [agents, perspective]);
  const panelSources = filterByPerspective(view?.sources ?? [], perspective);
  const panelArtifacts = filterByPerspective(artifacts, perspective);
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

  const [taskOrigin, setTaskOrigin] = useState<{ rect: DOMRect; at: number }>();
  const navigate = useCallback(
    (ws: string, th = "", push = true, task = "", view?: ProjectView) => {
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
      setLightbox(null);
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
      setTaskOrigin(undefined);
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
      livenessClearedAt.current = {};
      if (push) {
        const query =
          !task &&
          !th &&
          (nextView === "tasks" ||
            nextView === "usage" ||
            nextView === "learning" ||
            nextView === "studio")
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
    },
    [],
  );
  navigateRef.current = navigate;
  const loadSpaces = useCallback(async () => {
    const result = await listWorkspaces();
    setWorkspaces(result.items ?? []);
    return result.items ?? [];
  }, []);
  const loadGlobalAgents = useCallback(async () => {
    const result = await listGlobalAgents();
    setGlobalAgents(result.items ?? []);
  }, []);
  const refreshSettings = globalSettings.refresh;
  const loadSettings = useCallback(async () => {
    await refreshSettings();
  }, [refreshSettings]);
  const loadMembers = useCallback(async (id: string) => {
    const result = await listWorkspaceAgents(id);
    if (currentWorkspace.current === id) setAgents(result.items ?? []);
  }, []);
  const loadThreads = useCallback(async (id: string) => {
    const items: Thread[] = [];
    let cursor = "";
    do {
      const result = await listWorkspaceThreads(id, cursor);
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
      await deleteThread(thread.id);
      pendingSubmission.current.delete(thread.id);
      setThreads((current) => current.filter((item) => item.id !== thread.id));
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
        listThreadArtifacts(id),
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
      setArtifacts((current) =>
        mergeArtifacts(current, deliverables.items ?? []),
      );
      setCandidates(candidateItems);
      const stale = result.runs.filter(
        (run) => !settledSteps.current.has(run.id),
      );
      const loaded = await Promise.all(stale.map((run) => getRun(run.id)));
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
                livenessClearedAt.current[item.run.id],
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
  useRunStream({
    inspectedRun,
    messages: view?.messages.items,
    seededRunID,
    setSeededRunID,
    threadID,
    workspaceID,
    refreshThread,
    loadThreads,
    requestPermissions: permissions.request,
    setView,
    setArtifacts,
    setStepsByRun,
    setAttemptsByRun,
    setEvents,
    setLivenessByRun,
    setConnection,
    setError,
    messageCursorRef,
    confirmedSeq,
    appliedDelta,
    snapshotSeq,
    messageWatermark,
    livenessClearedAt,
    settledSteps,
  });
  const openedSource = useRef("");
  useEffect(() => {
    const element = timeline.current;
    if (!element || !view) return;
    const target = location.hash.slice(1);
    if (target.startsWith("message-") && openedSource.current !== target) {
      const source = document.getElementById(target);
      if (source && element.contains(source)) {
        openedSource.current = target;
        follows.current = false;
        source.scrollIntoView({ block: "center" });
        return;
      }
    }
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
      const bootstrapped = await bootstrapWorkspace(
        { workspace_id: workspaceID, title: threadTitle(text) },
        key,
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
      thread = await createWorkspaceThread(workspaceID, {
        title: threadTitle(text),
        // The server applies the global default coordinator when omitted.
        agent_ids: newThreadMembers
          .slice(0, system.limits?.thread_members ?? 32)
          .map((agent) => agent.id),
      });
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
      setError(t("资料原件不能超过 8 MiB", "Each file cannot exceed 8 MiB"));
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
        await submitTaskInbox(currentRun.task_id, {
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
            ...(privateMode
              ? {
                  audience: "private",
                  visible_to: privateVisibleTo,
                }
              : {}),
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
      await submitThreadRun(id, input, pending.key);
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
      setPrivateMode(false);
      setPrivateVisibleTo([]);
      setArtifactRef(undefined);
      messageCursorRef.current = "";
      viewCursor.current = "";
      setMessageCursor("");
      follows.current = true;
      await refreshThread(id);
      await loadThreads(currentWorkspace.current);
    } catch (error) {
      if (error instanceof APIError && error.status > 0 && error.status < 500) {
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
      throw new Error(
        t(
          "上次提交的结果仍待确认，请重试原指令。",
          "The previous submission is unconfirmed. Retry the original message.",
        ),
      );
    }
    const submission = {
      message: text,
      key: previous?.key || crypto.randomUUID(),
      threadID: threadID ?? previous?.threadID,
    };
    studioSubmissions.current.set(scope, submission);
    try {
      if (!submission.threadID) {
        const created = await bootstrapWorkspace(
          {
            workspace_id: workspaceID,
            title: threadTitle(text),
          },
          submission.key,
        );
        submission.threadID = created.thread.id;
      }
      await submitThreadRun(
        submission.threadID,
        {
          message: text,
          targets: [],
          source_urls: [],
          source_ids: [],
          artifact_refs: [],
          research_scope: "auto",
          retry_of_run_id: "",
        } satisfies RunInput,
        submission.key,
      );
    } catch (failure) {
      if (
        failure instanceof APIError &&
        failure.status >= 400 &&
        failure.status < 500
      ) {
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
  const stopRun = useCallback(
    async (runID: string) => {
      try {
        await cancelRun(runID);
        await refreshThread(threadID);
      } catch (error) {
        setError(errorText(error));
      }
    },
    [threadID, refreshThread],
  );
  async function stop() {
    if (!currentRun) return;
    await stopRun(currentRun.id);
  }
  const resume = useCallback(async (runID: string) => {
    if (busy || active) return;
    setBusy(true);
    setError("");
    try {
      await resumeRun(runID);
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
  }, [busy, active, threadID, workspaceID, refreshThread, loadThreads]);
  const retry = useCallback(async (runID: string, stepID: string) => {
    if (busy || active) return;
    setBusy(true);
    setError("");
    try {
      const identity = `${runID}/${stepID}`;
      const key = memberRetryKeys.current.get(identity) ?? crypto.randomUUID();
      memberRetryKeys.current.set(identity, key);
      await retryRunStep(runID, stepID, key);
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
  }, [busy, active, threadID, workspaceID, refreshThread, loadThreads]);
  async function saveFeedback(value: string) {
    if (!artifact) return;
    try {
      const updated = await updateArtifactFeedback(
        artifact.id,
        artifact.version,
        value,
        artifact.revision,
      );
      setArtifact(updated);
      await refreshThread(threadID);
    } catch (error) {
      setError(errorText(error));
    }
  }
  const openSource = useCallback((value: Source | string) => {
    setTab("sources");
    setPanelOpen(true);
    const id = typeof value === "string" ? value : value.id;
    setSourceID(id);
    // The list only carries metadata; always read the captured body here.
    const generation = ++sourceGeneration.current;
    setSource(undefined);
    setSourceLoading(true);
    void getSource(id)
      .then((loaded) => {
        if (generation === sourceGeneration.current) setSource(loaded);
      })
      .catch((error) => {
        if (generation === sourceGeneration.current) setError(errorText(error));
      })
      .finally(() => {
        if (generation === sourceGeneration.current) setSourceLoading(false);
      });
  }, []);
  const browseMessages = useCallback(async (cursor: string) => {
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
  }, [threadID, messagePaging, refreshThread]);
  const convertToTask = useCallback(() => setTaskConversion(true), []);
  const refreshTimeline = useCallback(
    (id: string) =>
      void refreshThread(id).catch((failure) => setError(errorText(failure))),
    [refreshThread],
  );
  const navigateTask = useCallback(
    (ws: string, id: string) => navigate(ws, "", true, id),
    [navigate],
  );
  const openArtifact = useCallback((selected: Artifact) => {
    setArtifact(selected);
    setModal({ kind: "artifact" });
  }, []);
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
            {t(
              "请确认本地服务仍在运行。",
              "Please make sure the local service is still running.",
            )}
          </p>
        ) : (
          <p>{t("正在连接本地工作空间…", "Connecting to local workspace…")}</p>
        )}
      </main>
    );

  const messages = view?.messages.items ?? [];
  const hiddenMessages =
    perspective.kind === "god"
      ? 0
      : messages.reduce(
          (count, item) =>
            count + (visibleInPerspective(item, perspective) ? 0 : 1),
          0,
        );
  const composer = (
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
        setAttachments((current) => current.filter((item) => item.id !== id));
        const removed = attachments.find((item) => item.id === id);
        if (removed?.source) {
          void deleteSourceImport(removed.source.id).catch((failure) =>
            setError(errorText(failure)),
          );
        }
      }}
      coordinator={coordinator}
      // The global permission is the only truth; a workspace value is
      // inert audit data and must never drive the Composer.
      executionMode={globalSettings.loading && !settings ? undefined : mode}
      onExecutionModeChange={changeExecutionMode}
      planOnly={planOnly}
      onPlanOnlyChange={setPlanOnly}
      privateMode={privateMode}
      onPrivateModeChange={setPrivateMode}
      privateVisibleTo={privateVisibleTo}
      onPrivateVisibleToChange={setPrivateVisibleTo}
      error={error}
      onDismissError={() => setError("")}
      // One notice per accepted user turn; retries inside that turn
      // share the root id and never persist a "shown" flag.
      failureNoticeID={
        !active && memberFailures.length ? latestTurnRunID(runs) : undefined
      }
      failedSteps={memberFailures.map(({ step }) => step)}
      onRetryMember={(stepID) => {
        const failure = memberFailures.find(({ step }) => step.id === stepID);
        if (failure) void retry(failure.runID, stepID);
      }}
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
              {t(
                "上次提交等待确认。",
                "Previous submission awaiting confirmation.",
              )}
              <button
                type="button"
                className={cx("small")}
                disabled={busy}
                onClick={() =>
                  void send(pendingSubmission.current.get(threadID)?.input)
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
  );
  const showTabbar = phone && !threadID && !taskID;
  const hideWorkspaceSidebar =
    !!taskID || (!threadID && projectView !== "home");
  const studioView = !taskID && !threadID && projectView === "studio";
  const projectNav = (
    <ProjectRail
      active={threadID ? "home" : taskID ? "tasks" : projectView}
      pendingPermissions={permissions.pending.length}
      threads={threads}
      variant={showTabbar ? "tabbar" : "sidebar"}
      compact={!phone && studioView}
      onHome={() => navigate(workspaceID, "", true, "", "home")}
      onTasks={() => navigate(workspaceID, "", true, "", "tasks")}
      onUsage={() => navigate(workspaceID, "", true, "", "usage")}
      onLearning={() => navigate(workspaceID, "", true, "", "learning")}
      onStudio={() => navigate(workspaceID, "", true, "", "studio")}
      onSettings={() => setModal({ kind: "settings" })}
    />
  );
  const shell = (
    <div
      className={`${cx("app-shell")} ${permissionStyles.sheetBackground}`}
      data-surface={
        studioView ? "studio" : hideWorkspaceSidebar ? "global" : "workspace"
      }
      data-tabbar={showTabbar ? "true" : undefined}
    >
      <a
        className={cx("skip-link")}
        href={
          studioView
            ? "#studio-command"
            : hideWorkspaceSidebar
              ? "#workspace-content"
              : "#composer-input"
        }
      >
        {hideWorkspaceSidebar && !studioView
          ? t("跳到主要内容", "Skip to main content")
          : t("跳到输入框", "Skip to composer")}
      </a>
      <Sidebar
        open={navOpen}
        close={() => setNavOpen(false)}
        navigation={showTabbar ? undefined : projectNav}
        compact={!phone && studioView}
        onSettings={() => setModal({ kind: "settings" })}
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
      {showTabbar && projectNav}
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
          <WorkspaceTopbar
            hideWorkspaceSidebar={hideWorkspaceSidebar}
            navOpen={navOpen}
            onOpenNav={() => setNavOpen(true)}
            view={view}
            workspace={workspace}
            projectView={projectView}
            taskID={taskID}
            threadID={threadID}
            setTaskViewSwitchTarget={setTaskViewSwitchTarget}
            agents={agents}
            activeCandidates={activeCandidates}
            pendingChangedFiles={pendingChangedFiles}
            panelOpen={panelOpen}
            tab={tab}
            perspective={perspective}
            onPerspective={setPerspective}
            hiddenMessages={hiddenMessages}
            onScrollTop={() => scrollTimeline("top")}
            onScrollBottom={() => scrollTimeline("bottom")}
            onOpenTask={(id) => navigate(workspaceID, "", true, id)}
            onEditThread={() => setModal({ kind: "edit-thread" })}
            onOpenAgents={() => setModal({ kind: "agents" })}
            onToggleChanges={() => {
              if (panelOpen && tab === "changes") {
                setPanelOpen(false);
              } else {
                setTab("changes");
                setPanelOpen(true);
              }
            }}
            onTogglePanel={() => setPanelOpen((current) => !current)}
          />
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
          <main
            className={cx("conversation")}
            id="workspace-content"
            tabIndex={-1}
            data-view={
              !taskID && !threadID && projectView === "home"
                ? "home"
                : undefined
            }
          >
            <div
              className={cx("timeline-wrap")}
              data-has-dock={
                !taskID && threadID && view?.thread ? "true" : undefined
              }
            >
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
                    key={taskID}
                    taskID={taskID}
                    origin={taskOrigin}
                    agents={agents}
                    globalAgents={globalAgents}
                    workspaceName={workspace?.name}
                    autoApplyOnAccept={settings?.auto_apply_on_accept ?? true}
                    autoCommitOnAccept={settings?.auto_commit_on_accept ?? true}
                    onOpenThread={(id) => navigate(workspaceID, id)}
                    onOpenTask={(id) => navigate(workspaceID, "", true, id)}
                    onBack={() => navigate(workspaceID, "", true, "", "tasks")}
                    onOpenArtifact={openArtifact}
                  />
                ) : (
                  !threadID &&
                  (projectView === "tasks" ? (
                    <TaskBoardPage
                      viewSwitchTarget={taskViewSwitchTarget}
                      onOpenThread={(ws, id) => navigate(ws, id)}
                      onOpenTask={(ws, id) => {
                        const title = document.activeElement;
                        navigate(ws, "", true, id);
                        if (
                          title instanceof HTMLElement &&
                          title.dataset.taskTitle === id
                        ) {
                          setTaskOrigin({
                            rect: title.getBoundingClientRect(),
                            at: performance.now(),
                          });
                        }
                      }}
                    />
                  ) : projectView === "usage" ? (
                    <UsagePage
                      globalAgents={globalAgents}
                      onOpenThread={(ws, id) => navigate(ws, id)}
                      onOpenTask={(ws, id) => navigate(ws, "", true, id)}
                    />
                  ) : projectView === "learning" ? (
                    <LearningPage
                      workspaceID={workspaceID}
                      members={available}
                      onOpenSettings={() =>
                        setModal({ kind: "settings", tab: "learning" })
                      }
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
                      key={workspace.id}
                      threads={threads}
                      onThread={(id) => navigate(workspace.id, id)}
                      onOpenNav={() => setNavOpen(true)}
                      workspace={workspace}
                      members={available.length}
                      crew={available}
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
                    >
                      {composer}
                    </ProjectHome>
                  ) : (
                    <Welcome
                      onCreate={() => setModal({ kind: "workspace" })}
                      onPick={(sample) => {
                        updateDraft(sample);
                        document.getElementById("composer-input")?.focus();
                      }}
                    />
                  ))
                )}
                <ConversationTimeline
                  view={view}
                  runs={runs}
                  turns={turns}
                  inspectedRun={inspectedRun}
                  currentRun={currentRun}
                  threadID={threadID}
                  workspaceID={workspaceID}
                  agents={agents}
                  perspective={perspective}
                  artifacts={artifacts}
                  messages={messages}
                  stepsByRun={stepsByRun}
                  attemptsByRun={attemptsByRun}
                  connection={connection}
                  latestLiveness={latestLiveness}
                  events={events}
                  busy={busy}
                  active={active}
                  pendingPermissionCount={permissions.pending.length}
                  pendingStepIDs={pendingStepIDs}
                  messageCursor={messageCursor}
                  messagePaging={messagePaging}
                  onBrowseMessages={browseMessages}
                  onConvertToTask={convertToTask}
                  onRefreshThread={refreshTimeline}
                  onNavigateTask={navigateTask}
                  onSetModal={setModal}
                  onOpenMedia={openMedia}
                  onOpenArtifact={openArtifact}
                  onOpenSource={openSource}
                  onRetry={retry}
                  onResume={resume}
                  onStop={stopRun}
                />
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
              permissions.current && (
                <PermissionQueue
                  key={threadID}
                  items={permissions.pending}
                  current={permissions.current}
                  deferred={permissions.deferred}
                  reviewTrigger={permissions.reviewTrigger}
                  phone={phone}
                  agents={agents}
                  onDecide={decidePermission}
                  onDismiss={permissions.dismiss}
                  onReview={permissions.review}
                />
              )}
            {!taskID && threadID && (view?.open_questions?.length ?? 0) > 0 && (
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
                onOpenMedia={openMedia}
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
            {!taskID &&
              (threadID || (!workspace && projectView === "home")) &&
              composer}
          </main>
          <ContextPanel
            open={panelOpen}
            close={() => {
              setPanelOpen(false);
              document.getElementById("context-toggle")?.focus();
            }}
            tab={tab}
            setTab={setTab}
            sources={panelSources}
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
            onOpenMedia={openMedia}
            artifacts={panelArtifacts}
            onArtifact={openArtifact}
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
                if (
                  (view?.sources ?? []).length === 0 &&
                  artifacts.length === 0
                ) {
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
                if (
                  (view?.sources ?? []).length === 0 &&
                  artifacts.length === 0
                ) {
                  setPanelOpen(false);
                }
                setTab(artifacts.length > 0 ? "artifacts" : "sources");
              }
              void refreshThread(threadID).catch((error) =>
                setError(errorText(error)),
              );
            }}
            onDiffCandidate={(item) =>
              candidateDiff(threadID, item.execution.id)
            }
            onExportCandidateBranch={(item) =>
              exportCandidateBranch(threadID, item.execution.id)
            }
          />
        </div>
      </section>
      {taskConversion && view && workspace && (
        <Modal
          title={t("转为任务", "Convert to Task")}
          close={() => setTaskConversion(false)}
        >
          <TaskCreateForm
            workspaces={{ [workspace.id]: workspace.name }}
            workspaceID={workspace.id}
            threadID={view.thread.id}
            initialGoal={
              view.messages.items
                .filter((message) => message.role === "user")
                .at(-1)?.content || view.thread.title
            }
            onCancel={() => setTaskConversion(false)}
            onCreated={(task, run) => {
              setTaskConversion(false);
              if (run) navigate(task.task.workspace_id, run.thread_id);
              else {
                void refreshThread(view.thread.id);
              }
            }}
          />
        </Modal>
      )}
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
        saveSettings={(value, options) => patchSettings(value, options)}
        refreshSettings={refreshSettings}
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
        lightbox={lightbox}
        closeLightbox={closeLightbox}
        onOpenMedia={openMedia}
      />
    </div>
  );
  return <MemoryContext value={memoryProject}>{shell}</MemoryContext>;
}
