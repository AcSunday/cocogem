import { activeWorkspaceFirst } from "../lib/workspaceLabel";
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
  deleteGlobalAgent,
  deleteSourceImport,
  deleteThread,
  getRun,
  getSettings,
  getSource,
  getSystem,
  saveWorkspace,
  listGlobalAgents,
  listNotifications,
  markNotificationRead,
  markAllNotificationsRead,
  clearNotifications,
  listThreadArtifacts,
  listWorkspaceAgents,
  listWorkspaces,
  listWorkspaceThreads,
  logoutSession,
  resumeRun,
  retryRunStep,
  saveGlobalAgent,
  setThreadUnread,
  submitTaskInbox,
  submitThreadRun,
  updateArtifactFeedback,
  type Agent,
  type Artifact,
  type Attempt,
  type CandidateView,
  type Event,
  type Notification,
  type RunView,
  type RunInput,
  type Run,
  type Message,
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
import { getThreadLearning, type ThreadLearningView } from "../api/learning";
import {
  InsightsPage,
  type InsightsTab,
} from "../features/insights/InsightsPage";
import type { SettingsTab } from "../features/settings/SettingsPage";
import type { Appearance } from "../lib/appearance";
import { BrandLogo } from "../components/ui/BrandLogo";
import {
  Composer,
  type ComposerAttachment,
} from "../features/conversation/Composer";
import { ConversationHeader } from "../features/conversation/ConversationHeader";
import {
  ContextPanel,
  type PanelTab,
} from "../features/conversation/ContextPanel";
import { Icon } from "../components/ui/Icon";
import { QuestionPromptCard } from "../features/conversation/QuestionPromptCard";
import { ProjectHome } from "../features/workspace/ProjectHome";
import { AppTopbar, type PrismDeck } from "../features/shell/AppTopbar";
import { CommandPalette } from "../features/shell/CommandPalette";
import {
  notificationDestination,
  readNotificationFocus,
  type NotificationFocus,
} from "../features/shell/notificationLinks";
import { NotificationDrawer } from "../features/shell/NotificationDrawer";
import {
  GemBurstOverlay,
  type GemBurstEvent,
} from "../features/shell/MotionPrimitives";
import { CatPortrait } from "../features/studio/CatSprite";
import { ToastStack, type ToastItem } from "../features/shell/ToastStack";
import { PHONE_QUERY, SIDEBAR_DRAWER_QUERY, useMedia } from "../lib/media";
import { StudioPage } from "../features/studio/StudioPage";
import { TaskBoardPage } from "../features/tasks/TaskBoardPage";
import { TaskDetail } from "../features/tasks/TaskDetail";
import { TaskCreateForm } from "../features/tasks/TaskCreateForm";
import { Modal } from "../components/ui/Modal";
import { useTurnHistory } from "../features/conversation/useTurnHistory";
import { failedMemberRetries, latestTurnRunID } from "../lib/retry";
import { useTaskIndex } from "../features/shell/useTaskIndex";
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
import type { TaskArtifactState } from "../lib/tasks";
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
import prismShell from "../styles/prism-shell.module.css";

const cx = scoped(base, controls, layout, conversation, panels);

type ProjectView =
  | "home"
  | "conversation"
  | "tasks"
  | "studio"
  | "insights"
  | "usage"
  | "learning"
  | "settings";

function resolveTheme(mode: Appearance): "dark" | "light" {
  if (mode === "light" || mode === "dark") return mode;
  return window.matchMedia?.("(prefers-color-scheme: light)")?.matches
    ? "light"
    : "dark";
}

function deckOf(
  view: ProjectView,
  threadID: string,
  taskID: string,
): PrismDeck {
  if (taskID) return "tasks";
  if (threadID || view === "conversation") return "conversation";
  if (view === "tasks") return "tasks";
  if (view === "studio") return "studio";
  if (
    view === "insights" ||
    view === "usage" ||
    view === "learning" ||
    view === "settings"
  )
    return "insights";
  return "home";
}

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
    viewParam === "conversation"
      ? "conversation"
      : viewParam === "tasks"
        ? "tasks"
        : viewParam === "studio"
          ? "studio"
          : viewParam === "insights"
            ? "insights"
            : viewParam === "usage"
              ? "usage"
              : viewParam === "learning"
                ? "learning"
                : viewParam === "settings"
                  ? "settings"
                  : "home";
  return {
    workspace: match?.[1] ?? "",
    focus: readNotificationFocus(location.hash, location.search),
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
  const [systemDark, setSystemDark] = useState<boolean>(
    () =>
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-color-scheme: dark)").matches,
  );
  useEffect(() => {
    if (
      typeof window === "undefined" ||
      typeof window.matchMedia !== "function"
    ) {
      return;
    }
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const sync = (event: MediaQueryListEvent) => setSystemDark(event.matches);
    setSystemDark(mq.matches);
    mq.addEventListener?.("change", sync);
    return () => mq.removeEventListener?.("change", sync);
  }, []);
  const resolvedAppearance: "dark" | "light" =
    appearance === "dark"
      ? "dark"
      : appearance === "light"
        ? "light"
        : systemDark
          ? "dark"
          : "light";
  useEffect(() => {
    document.documentElement.dataset.theme = resolvedAppearance;
  }, [resolvedAppearance]);
  const changeAppearance = (
    value: Appearance,
    origin?: { x: number; y: number },
  ) => {
    const apply = () => {
      setAppearance(value);
      document.documentElement.dataset.appearance = value;
      document.documentElement.dataset.theme = resolveTheme(value);
      try {
        localStorage.setItem("cocogem-appearance", value);
      } catch {
        // The current choice still applies if browser storage is unavailable.
      }
    };
    const doc = document as Document & {
      startViewTransition?: (cb: () => void) => { ready: Promise<void> };
    };
    if (
      origin &&
      doc.startViewTransition &&
      !window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches
    ) {
      const transition = doc.startViewTransition(apply);
      const maxRadius = Math.hypot(
        Math.max(origin.x, window.innerWidth - origin.x),
        Math.max(origin.y, window.innerHeight - origin.y),
      );
      void transition.ready.then(() => {
        document.documentElement.animate(
          {
            clipPath: [
              `circle(0px at ${origin.x}px ${origin.y}px)`,
              `circle(${maxRadius}px at ${origin.x}px ${origin.y}px)`,
            ],
          },
          {
            duration: 480,
            easing: "cubic-bezier(0.16, 1, 0.3, 1)",
            pseudoElement: "::view-transition-new(root)",
          },
        );
      });
      return;
    }
    apply();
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
  const [insightsTab, setInsightsTab] = useState<InsightsTab>(() => {
    const initial = pathSelection().view;
    return initial === "learning"
      ? "learning"
      : initial === "settings"
        ? "settings"
        : "usage";
  });
  const [settingsTab, setSettingsTab] = useState<SettingsTab | undefined>();
  const [commandOpen, setCommandOpen] = useState(false);
  const [notifOpen, setNotifOpen] = useState(false);
  const [notifications, setNotifications] = useState<Notification[]>([]);
  const [unreadNotifCount, setUnreadNotifCount] = useState(0);
  const {
    tasks: taskIndex,
    reviews,
    decisions,
    taskGateThreads,
    updateBoard,
    refresh: refreshIndex,
  } = useTaskIndex();
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const [gemBurst, setGemBurst] = useState<GemBurstEvent | null>(null);
  const triggerGemBurst = useCallback(
    (label: string, color: GemBurstEvent["color"] = "emerald") => {
      setGemBurst({ id: Date.now(), label, color });
    },
    [],
  );
  const [threadsByWorkspace, setThreadsByWorkspace] = useState<
    Record<string, Thread[]>
  >({});
  const [agents, setAgents] = useState<Agent[]>([]);
  const [globalAgents, setGlobalAgents] = useState<Agent[]>([]);
  // Settings are the single global source for the permission choice; the hook
  // keeps Composer and 设置 → 执行权限 in sync across windows.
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
  const [notificationFocus, setNotificationFocus] = useState(
    () => pathSelection().focus,
  );
  const [messageCursor, setMessageCursor] = useState(
    notificationFocus?.cursor ?? "",
  );
  const [messagePaging, setMessagePaging] = useState(false);
  const [sourceID, setSourceID] = useState("");
  const [sourceLoading, setSourceLoading] = useState(false);
  const [error, setError] = useState("");
  // Anything that escapes a handler lands in the same dismissible notice.
  useUnhandledRejection(setError);
  const [ready, setReady] = useState(false);
  const [busy, setBusy] = useState(false);
  const [modal, setModalRaw] = useState<ModalState | null>(null);
  const setModal = useCallback(
    (next: ModalState | null) => {
      if (next?.kind === "settings") {
        setSettingsTab(next.tab);
        setInsightsTab("settings");
        currentProjectView.current = "settings";
        setProjectView("settings");
        currentThread.current = "";
        setThreadID("");
        currentTask.current = "";
        setTaskID("");
        setModalRaw(null);
        history.pushState(
          {},
          "",
          workspaceID ? `/w/${workspaceID}?view=settings` : "/?view=settings",
        );
        return;
      }
      setModalRaw(next);
    },
    [workspaceID],
  );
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
  const phone = useMedia(PHONE_QUERY);
  const sidebarDrawer = useMedia(SIDEBAR_DRAWER_QUERY);
  const [navOpen, setNavOpen] = useState(!sidebarDrawer);
  useEffect(() => {
    if (sidebarDrawer) setNavOpen(false);
  }, [sidebarDrawer]);
  const [panelOpen, setPanelOpen] = useState(false);
  useEffect(() => {
    if (!panelOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target;
      if (!(target instanceof Element)) return;
      if (
        target.closest(
          "#collaboration-panel, #context-toggle, #changes-toggle, dialog, [role='dialog'], [role='alertdialog'], [role='menu'], [role='listbox'], [role='tooltip']",
        )
      ) {
        return;
      }
      setPanelOpen(false);
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [panelOpen]);
  // Live streaming waits until the current run's recent window is seeded.
  const [seededRunID, setSeededRunID] = useState("");
  const timeline = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (!threadID && !taskID && timeline.current) {
      timeline.current.scrollTop = 0;
    }
  }, [threadID, taskID, projectView, workspaceID]);
  useEffect(() => {
    // Global surfaces (tasks, insights) do not share the conversation panel.
    if (
      taskID ||
      (!threadID && projectView !== "home" && projectView !== "conversation")
    ) {
      setSettingsTab(undefined);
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
  const refreshTaskIndex = useCallback(() => {
    // The visible list already supplies its snapshot to the shell through
    // onBoardChange. Details and all other pages still refresh the badge.
    if (
      !currentTask.current &&
      !currentThread.current &&
      currentProjectView.current === "tasks"
    )
      return;
    return refreshIndex();
  }, [refreshIndex]);
  const refreshGeneration = useRef(0);
  const sourceGeneration = useRef(0);
  // Page browsing replaces the page instead of accumulating all history.
  const openedSource = useRef("");
  const messageCursorRef = useRef(messageCursor);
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
  const navigationWorkspaces = useMemo(
    () => activeWorkspaceFirst(workspaces, workspaceID),
    [workspaces, workspaceID],
  );
  const [threadLearning, setThreadLearning] = useState<ThreadLearningView>();
  const learningPollTimers = useRef<ReturnType<typeof setTimeout>[]>([]);
  const clearLearningPolls = useCallback(() => {
    for (const handle of learningPollTimers.current) clearTimeout(handle);
    learningPollTimers.current = [];
  }, []);
  const refreshThreadLearning = useCallback(
    async (id = currentThread.current) => {
      if (!id) {
        setThreadLearning(undefined);
        return;
      }
      try {
        const res = await getThreadLearning(id);
        if (currentThread.current === id) setThreadLearning(res);
      } catch {
        // Keep chat usable if learning metadata is unavailable.
      }
    },
    [],
  );
  const scheduleThreadLearningFollowUps = useCallback(
    (id = currentThread.current) => {
      clearLearningPolls();
      if (!id) return;
      void refreshThreadLearning(id);
      for (const delay of [500, 1500, 3500, 7000, 14000]) {
        learningPollTimers.current.push(
          setTimeout(() => {
            if (currentThread.current === id) void refreshThreadLearning(id);
          }, delay),
        );
      }
    },
    [clearLearningPolls, refreshThreadLearning],
  );
  useEffect(() => {
    setThreadLearning(undefined);
    clearLearningPolls();
    if (!threadID) return;
    void refreshThreadLearning(threadID);
    return clearLearningPolls;
  }, [threadID, refreshThreadLearning, clearLearningPolls]);
  const runs = view?.runs ?? [];
  const currentRun = runs.at(-1);
  useEffect(() => {
    if (!threadID || !currentRun) return;
    if (currentRun.status === "succeeded") {
      scheduleThreadLearningFollowUps(threadID);
    } else if (
      currentRun.status === "queued" ||
      currentRun.status === "running"
    ) {
      clearLearningPolls();
    }
  }, [
    threadID,
    currentRun?.id,
    currentRun?.status,
    scheduleThreadLearningFollowUps,
    clearLearningPolls,
  ]);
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
  const permissionFocus = useMemo(
    () =>
      notificationFocus?.anchor.startsWith("permission-")
        ? { id: notificationFocus.anchor.slice("permission-".length) }
        : undefined,
    [notificationFocus],
  );
  const permissions = usePermissionRequests(
    threadID,
    currentRun,
    permissionFocus,
  );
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
      activeMS?: number,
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
        await submitPermissionDecision(request, decision, grantScope, activeMS);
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
  const previousStarter = useRef<{ key: string; text: string } | undefined>(
    undefined,
  );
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
    (
      ws: string,
      th = "",
      push = true,
      task = "",
      view?: ProjectView,
      focus?: NotificationFocus,
    ) => {
      const nextView = view ?? (task ? "tasks" : "home");
      // Re-selecting the current destination must not clear the loaded view:
      // none of the thread effects would rerun for the same thread id.
      const sameDestination =
        ws === currentWorkspace.current &&
        th === currentThread.current &&
        task === currentTask.current &&
        (nextView === currentProjectView.current ||
          (Boolean(th) && !task && nextView === "conversation"));
      if (sameDestination && !focus && push) {
        if (nextView !== currentProjectView.current) {
          currentProjectView.current = nextView;
          setProjectView(nextView);
        }
        return;
      }
      if (push) {
        const hash = focus?.anchor
          ? "#" + encodeURIComponent(focus.anchor)
          : "";
        const query = focus?.cursor
          ? "?" + new URLSearchParams({ cursor: focus.cursor })
          : !task &&
              !th &&
              (nextView === "conversation" ||
                nextView === "tasks" ||
                nextView === "studio" ||
                nextView === "insights" ||
                nextView === "usage" ||
                nextView === "learning" ||
                nextView === "settings")
            ? `?view=${nextView}`
            : "";
        history.pushState(
          {},
          "",
          ws
            ? `/w/${ws}${task ? `/tasks/${task}` : th ? `/t/${th}` : ""}${query}${hash}`
            : `/${query}`,
        );
      }
      setNotificationFocus(focus);
      openedSource.current = "";
      messageCursorRef.current = focus?.cursor ?? "";
      setMessageCursor(messageCursorRef.current);
      follows.current = !focus?.anchor.startsWith("message-");
      if (sameDestination) {
        // The new cursor may include the same message as the old page. Drop
        // the old page with the route change so it cannot claim focus just
        // before refreshThread unmounts it on browser Back/Forward.
        if (focus?.anchor.startsWith("message-")) setView(undefined);
        return;
      }
      if (
        nextView === "usage" ||
        nextView === "learning" ||
        nextView === "settings"
      ) {
        setInsightsTab(nextView);
      }
      setSettingsTab(undefined);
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
      viewCursor.current = "";
      setMessagePaging(false);
      confirmedSeq.current = {};
      appliedDelta.current = {};
      snapshotSeq.current = {};
      messageWatermark.current = {};
      livenessClearedAt.current = {};
    },
    [],
  );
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
    setThreadsByWorkspace((prev) => ({ ...prev, [id]: items }));
    if (currentWorkspace.current === id) setThreads(items);
  }, []);
  const loadAllThreads = useCallback(async (spaces: Workspace[]) => {
    if (!spaces.length) {
      setThreadsByWorkspace({});
      setThreads([]);
      return;
    }
    const entries = await Promise.all(
      spaces.map(async (ws) => {
        const items: Thread[] = [];
        let cursor = "";
        do {
          const result = await listWorkspaceThreads(ws.id, cursor);
          items.push(...(result.items ?? []));
          cursor = result.next_cursor;
        } while (cursor);
        return [ws.id, items] as const;
      }),
    );
    const map = Object.fromEntries(entries);
    setThreadsByWorkspace(map);
    if (currentWorkspace.current && map[currentWorkspace.current]) {
      setThreads(map[currentWorkspace.current]);
    }
  }, []);
  const notificationRequest = useRef(0);
  const loadNotifications = useCallback(async () => {
    const generation = ++notificationRequest.current;
    try {
      const data = await listNotifications(200);
      if (generation !== notificationRequest.current) return;
      setNotifications(data.items ?? []);
      setUnreadNotifCount(data.unread_count ?? 0);
    } catch {
      // Quiet fallback when notification list fails transiently.
    }
  }, []);
  useEffect(() => {
    if (currentRun?.status === "succeeded") void refreshTaskIndex();
    if (currentRun?.status && terminal(currentRun.status))
      void loadNotifications();
  }, [currentRun?.id, currentRun?.status, refreshTaskIndex, loadNotifications]);
  useEffect(() => {
    if (notifOpen) void loadNotifications();
  }, [notifOpen, loadNotifications]);
  const toastTimersRef = useRef(new Set<number>());
  useEffect(() => {
    return () => {
      for (const timer of toastTimersRef.current) window.clearTimeout(timer);
      toastTimersRef.current.clear();
    };
  }, []);
  const pushToast = useCallback(
    (item: {
      kind: ToastItem["kind"];
      title: string;
      detail?: string;
      openDrawerOnClick?: boolean;
    }) => {
      const id = crypto.randomUUID();
      setToasts((prev) => [...prev.slice(-2), { id, ...item }]);
      const timer = window.setTimeout(() => {
        setToasts((prev) => prev.filter((toast) => toast.id !== id));
        toastTimersRef.current.delete(timer);
      }, 3600);
      toastTimersRef.current.add(timer);
    },
    [],
  );
  const petCatToast = useCallback(
    (agent: { display_name: string }) => {
      pushToast({
        kind: "cat",
        title: t(`摸了摸${agent.display_name}`, `Petted ${agent.display_name}`),
        detail: t(
          "呼噜呼噜，好感度与专注力 +1",
          "Purr purr, affection & focus +1",
        ),
      });
    },
    [pushToast],
  );
  const switchWorkspaceWithToast = useCallback(
    (id: string, targetView: ProjectView = "home") => {
      const prevID = currentWorkspace.current;
      const ws = workspaces.find((item) => item.id === id);
      navigate(id, "", true, "", targetView);
      if (ws && id !== prevID) {
        pushToast({
          kind: "info",
          title: t(`已切换至「${ws.name}」`, `Switched to "${ws.name}"`),
          detail: ws.root || ws.description || undefined,
        });
      }
    },
    [navigate, pushToast, workspaces],
  );
  const toggleThreadUnread = useCallback(
    async (thread: Thread) => {
      const nextUnread = !thread.unread;
      try {
        await setThreadUnread(thread.id, nextUnread);
        const wsID = thread.workspace_id || currentWorkspace.current;
        setThreadsByWorkspace((prev) => ({
          ...prev,
          [wsID]: (prev[wsID] ?? []).map((item) =>
            item.id === thread.id ? { ...item, unread: nextUnread } : item,
          ),
        }));
        setThreads((prev) =>
          prev.map((item) =>
            item.id === thread.id ? { ...item, unread: nextUnread } : item,
          ),
        );
        pushToast({
          kind: "info",
          title: nextUnread
            ? t("已标为未读", "Marked as unread")
            : t("已标为已读", "Marked as read"),
          detail: thread.title || undefined,
        });
      } catch (failure) {
        setError(errorText(failure));
      }
    },
    [pushToast],
  );
  // Deleting from the conversation list is recoverable: move it to the trash
  // immediately and reserve confirmation for permanent deletion.
  async function trashThread(thread: Thread) {
    setError("");
    try {
      await deleteThread(thread.id);
      pendingSubmission.current.delete(thread.id);
      setThreads((current) => current.filter((item) => item.id !== thread.id));
      const id = thread.workspace_id || currentWorkspace.current;
      setThreadsByWorkspace((prev) => ({
        ...prev,
        [id]: (prev[id] ?? []).filter((item) => item.id !== thread.id),
      }));
      pushToast({
        kind: "info",
        title: t("已移入回收站", "Moved to trash"),
        detail: thread.title || undefined,
      });
      if (thread.id === currentThread.current)
        navigate(id, "", true, "", "conversation");
      await loadThreads(id);
    } catch (failure) {
      setError(errorText(failure));
    }
  }
  const loadTurnDetails = useCallback(
    async (id: string, generation: number, selected: Run[]) => {
      const stale = selected.filter((run) => !settledSteps.current.has(run.id));
      if (!stale.length) return;
      // Bound requests even for a deep link or a turn with many retries.
      const batchSize = 6;
      const loaded: RunView[] = [];
      for (let i = 0; i < stale.length; i += batchSize) {
        if (generation !== refreshGeneration.current) return;
        loaded.push(
          ...(await Promise.all(
            stale.slice(i, i + batchSize).map((run) => getRun(run.id)),
          )),
        );
      }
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

  const { visibleTurns, turnOffset, earlierTurns, revealEarlier, showPage } =
    useTurnHistory({
      view,
      timeline,
      follows,
      refreshGeneration,
      messageCursor,
      loadTurnDetails,
      setError,
    });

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
      await showPage(result, cursor, generation);
    },
    [showPage],
  );

  useEffect(() => {
    let canceled = false;
    async function initialize() {
      try {
        const [spaces] = await Promise.all([
          loadSpaces(),
          loadGlobalAgents(),
          loadSettings(),
          loadNotifications(),
          refreshTaskIndex(),
        ]);
        void loadAllThreads(spaces);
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
      navigate(
        next.workspace,
        next.thread,
        false,
        next.task,
        next.view,
        next.focus,
      );
    };
    addEventListener("popstate", pop);
    return () => removeEventListener("popstate", pop);
  }, []);
  useEffect(() => {
    const onShortcut = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setCommandOpen((open) => !open);
        return;
      }
      if (event.key === "Escape" && !document.querySelector("dialog[open]")) {
        if (commandOpen) {
          setCommandOpen(false);
          return;
        }
        if (notifOpen) {
          setNotifOpen(false);
          return;
        }
        if (panelOpen) {
          setPanelOpen(false);
          document.getElementById("context-toggle")?.focus();
        }
      }
    };
    addEventListener("keydown", onShortcut);
    return () => removeEventListener("keydown", onShortcut);
  }, [commandOpen, notifOpen, panelOpen]);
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
  useEffect(() => {
    if (!ready || !workspaces.length) return;
    let inFlight = false;
    const refresh = async () => {
      if (document.visibilityState !== "visible" || inFlight) return;
      inFlight = true;
      try {
        await Promise.all([
          loadAllThreads(workspaces),
          loadNotifications(),
          refreshTaskIndex(),
        ]);
      } catch {
        // The main actions surface errors; background polling stays quiet.
      } finally {
        inFlight = false;
      }
    };
    const timer = setInterval(() => void refresh(), 4000);
    const onVisibility = () => void refresh();
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [ready, workspaces, loadAllThreads, loadNotifications, refreshTaskIndex]);
  const threadRefreshFocus =
    notificationFocus &&
    (notificationFocus.anchor === "" ||
      notificationFocus.anchor.startsWith("message-"))
      ? notificationFocus
      : undefined;
  const threadRefreshFocusRef = useRef(threadRefreshFocus);
  threadRefreshFocusRef.current = threadRefreshFocus;
  const lastRefreshFocusRef = useRef(threadRefreshFocus);
  useEffect(() => {
    if (ready && threadID) {
      lastRefreshFocusRef.current = threadRefreshFocusRef.current;
      setView(undefined);
      setCandidates([]);
      setCandidateNotice("");
      setEvents([]);
      void refreshThread(threadID).catch((error) => setError(errorText(error)));
      const matched =
        (threadsByWorkspace[workspaceID] ?? threads).find(
          (item) => item.id === threadID,
        ) ?? threads.find((item) => item.id === threadID);
      if (matched?.unread) {
        void setThreadUnread(threadID, false)
          .then(() => {
            const wsID = matched.workspace_id || workspaceID;
            setThreadsByWorkspace((prev) => ({
              ...prev,
              [wsID]: (prev[wsID] ?? []).map((item) =>
                item.id === threadID ? { ...item, unread: false } : item,
              ),
            }));
            setThreads((prev) =>
              prev.map((item) =>
                item.id === threadID ? { ...item, unread: false } : item,
              ),
            );
          })
          .catch(() => {});
      }
    }
  }, [ready, threadID, refreshThread]);
  useEffect(() => {
    if (
      ready &&
      threadID &&
      threadRefreshFocus &&
      lastRefreshFocusRef.current !== threadRefreshFocus
    ) {
      lastRefreshFocusRef.current = threadRefreshFocus;
      void refreshThread(threadID).catch((error) => setError(errorText(error)));
    }
  }, [ready, threadID, refreshThread, threadRefreshFocus]);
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
    onLearningUpdated: () => scheduleThreadLearningFollowUps(),
  });
  // Long streaming replies publish their Markdown less often than the raw
  // deltas. Follow actual measured growth, unless the reader scrolled away.
  useEffect(() => {
    const element = timeline.current;
    const content = element?.firstElementChild;
    if (
      !active ||
      !element ||
      !content ||
      typeof ResizeObserver === "undefined"
    )
      return;
    const observer = new ResizeObserver(() => {
      if (follows.current) element.scrollTop = element.scrollHeight;
    });
    observer.observe(content);
    return () => observer.disconnect();
  }, [active, threadID]);
  const previousMessages = useRef(view?.messages.items);
  useEffect(() => {
    const element = timeline.current;
    if (!element || !view) return;
    const newContent = previousMessages.current !== view.messages.items;
    previousMessages.current = view.messages.items;
    const target = notificationFocus?.anchor;
    if (target?.startsWith("message-") && openedSource.current !== target) {
      const source = document.getElementById(target);
      if (source && element.contains(source)) {
        openedSource.current = target;
        follows.current = false;
        source.scrollIntoView?.({ block: "center" });
        source.focus({ preventScroll: true });
        return;
      }
    }
    if (follows.current) {
      if (!active || typeof ResizeObserver === "undefined")
        element.scrollTop = element.scrollHeight;
      setNewMessages(false);
    } else if (newContent && !messageCursorRef.current) setNewMessages(true);
  }, [view?.messages.items, stepsByRun, active, notificationFocus]);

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
  function pickStarter(text: string, planning: boolean) {
    const last = previousStarter.current;
    previousStarter.current = { key: draftKey, text };
    setDrafts((current) => {
      const value = current[draftKey] ?? "";
      // Switching suggestions may replace only an untouched suggestion.
      const previous =
        last?.key === draftKey && value === last.text ? "" : value;
      if (previous === text || previous.startsWith(text + "\n\n"))
        return current;
      return {
        ...current,
        [draftKey]: previous ? text + "\n\n" + previous : text,
      };
    });
    if (planning) setPlanOnly(true);
    document.getElementById("composer-input")?.focus();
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
        if (privateMode || planOnly)
          throw new Error(
            t(
              "当前任务的补充说明无法保留私密或仅规划设置，请在这轮结束后发送。",
              "Task supplements cannot preserve private or plan-only settings. Send this message when the current turn finishes.",
            ),
          );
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
  const resume = useCallback(
    async (runID: string) => {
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
    },
    [busy, active, threadID, workspaceID, refreshThread, loadThreads],
  );
  const retry = useCallback(
    async (runID: string, stepID: string) => {
      if (busy || active) return;
      setBusy(true);
      setError("");
      try {
        const identity = `${runID}/${stepID}`;
        const key =
          memberRetryKeys.current.get(identity) ?? crypto.randomUUID();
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
    },
    [busy, active, threadID, workspaceID, refreshThread, loadThreads],
  );
  async function saveFeedback(value: string) {
    if (!artifact) return;
    const wasAlreadyAccepted = artifact.feedback === "accepted";
    try {
      const updated = await updateArtifactFeedback(
        artifact.id,
        artifact.version,
        value,
        artifact.revision,
      );
      setArtifact(updated);
      const inSourceThread = !!threadID && updated.thread_id === threadID;
      if (value === "accepted" && !wasAlreadyAccepted) {
        triggerGemBurst(artifact.title, "emerald");
        if (
          inSourceThread &&
          !taskID &&
          !view?.thread.task_id &&
          !currentRun?.task_id &&
          (!updated.audience || updated.audience === "public")
        )
          pushToast({
            kind: "gem",
            title: t("已验收并凝结宝石", "Accepted & crystallized gem"),
            detail: artifact.title,
            openDrawerOnClick: true,
          });
      }
      void loadNotifications();
      if (inSourceThread) await refreshThread(threadID);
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
  const browseMessages = useCallback(
    async (cursor: string) => {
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
    },
    [threadID, messagePaging, refreshThread],
  );
  const convertToTask = useCallback(() => setTaskConversion(true), []);
  const editMessage = useCallback(
    (message: Message, text: string, readOnly: boolean) => {
      if (message.thread_id !== currentThread.current) return;
      if (message.audience === "private") {
        setPrivateMode(true);
        setPrivateVisibleTo(message.visible_to ?? []);
      }
      if (readOnly) setPlanOnly(true);
      setDrafts((current) => {
        const previous = current[message.thread_id] ?? "";
        const value =
          !previous || previous === text ? text : text + "\n\n" + previous;
        return { ...current, [message.thread_id]: value };
      });
      requestAnimationFrame(() => {
        if (message.thread_id !== currentThread.current) return;
        const input =
          document.querySelector<HTMLTextAreaElement>("#composer-input");
        input?.focus();
        input?.setSelectionRange(text.length, text.length);
      });
    },
    [],
  );
  const openTimelineThread = useCallback(
    (ws: string, th: string) => navigate(ws || workspaceID, th),
    [navigate, workspaceID],
  );
  const refreshTimeline = useCallback(
    (id: string) =>
      void refreshThread(id).catch((failure) => setError(errorText(failure))),
    [refreshThread],
  );
  const navigateTask = useCallback(
    (ws: string, id: string, anchor?: "issues") => {
      navigate(ws, "", true, id);
      if (anchor) history.replaceState(history.state, "", "#" + anchor);
    },
    [navigate],
  );
  const openArtifact = useCallback(
    (
      selected: Artifact,
      state?: TaskArtifactState,
      sourceWorkspaceID?: string,
    ) => {
      setArtifact(selected);
      setModal({ kind: "artifact", state, sourceWorkspaceID });
    },
    [],
  );
  useEffect(() => {
    const anchor = notificationFocus?.anchor;
    if (!anchor?.startsWith("artifact-") || openedSource.current === anchor)
      return;
    const selected = artifacts.find(
      (item) =>
        item.thread_id === threadID &&
        "artifact-" + item.id + "-v" + item.version === anchor,
    );
    if (selected) {
      openedSource.current = anchor;
      openArtifact(selected);
    }
  }, [artifacts, notificationFocus, openArtifact, threadID]);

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
  const activeDeck = deckOf(projectView, threadID, taskID);
  const composer = (
    <Composer
      homeName={
        activeDeck === "home"
          ? (workspace?.name ?? t("未命名项目", "Untitled Project"))
          : undefined
      }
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
  const studioView = activeDeck === "studio";
  const showConvSidebar = activeDeck === "conversation";
  const pendingThreads = Object.values(threadsByWorkspace)
    .flat()
    .filter(
      (thread) =>
        (thread.pending_permissions ?? 0) > 0 &&
        !taskGateThreads.has(thread.id),
    );
  const activeTasks = taskIndex.filter(
    (item) => item.workspaceID === workspace?.id && item.focus === "running",
  );
  const pendingGateCount = pendingThreads.reduce(
    (sum, th) => sum + (th.pending_permissions ?? 0),
    0,
  );
  const liveRunStates = new Set(["queued", "running", "canceling"]);
  const activeRunStatus = (() => {
    if (!threadID) return undefined;
    if (currentRun) {
      return liveRunStates.has(currentRun.status)
        ? currentRun.status
        : undefined;
    }
    const threadMeta = view?.thread;
    if (!threadMeta?.active_run_id) return undefined;
    const status = threadMeta.active_run_status || "running";
    return liveRunStates.has(status) ? status : undefined;
  })();
  const runningThreadIDs = new Set<string>();
  for (const th of Object.values(threadsByWorkspace).flat()) {
    if (
      th.active_run_id &&
      (th.active_run_status ? liveRunStates.has(th.active_run_status) : true)
    ) {
      runningThreadIDs.add(th.id);
    }
  }
  if (threadID) {
    if (activeRunStatus) runningThreadIDs.add(threadID);
    else if (currentRun) runningThreadIDs.delete(threadID);
  }
  const runningThreadCount = runningThreadIDs.size;
  const openCleanNewThread = (wsID: string) => {
    navigate(wsID, "", true, "", "conversation");
    requestAnimationFrame(() => {
      document.getElementById("composer-input")?.focus();
    });
  };
  const shell = (
    <div
      className={`${prismShell.shell} ${permissionStyles.sheetBackground}`}
      data-surface={
        studioView
          ? "studio"
          : activeDeck === "conversation"
            ? "workspace"
            : "global"
      }
    >
      <div className={prismShell.backdrop} aria-hidden="true">
        <div className={`${prismShell.orb} ${prismShell.orbA}`} />
        <div className={`${prismShell.orb} ${prismShell.orbB}`} />
        <div className={`${prismShell.orb} ${prismShell.orbC}`} />
        <div className={prismShell.grid} />
      </div>
      <a
        className={cx("skip-link")}
        href={
          studioView
            ? "#studio-command"
            : activeDeck === "conversation" || activeDeck === "home"
              ? "#composer-input"
              : "#workspace-content"
        }
      >
        {activeDeck === "conversation" || activeDeck === "home"
          ? t("跳到输入框", "Skip to composer")
          : t("跳到主要内容", "Skip to main content")}
      </a>
      <AppTopbar
        deck={activeDeck}
        onDeck={(next) => {
          if (next === "home") navigate(workspaceID, "", true, "", "home");
          else if (next === "conversation") {
            const wsThreads = threadsByWorkspace[workspaceID] ?? threads;
            const target = threadID || wsThreads[0]?.id || "";
            navigate(workspaceID, target, true, "", "conversation");
          } else if (next === "tasks")
            navigate(workspaceID, "", true, "", "tasks");
          else if (next === "studio")
            navigate(workspaceID, "", true, "", "studio");
          else navigate(workspaceID, "", true, "", insightsTab);
        }}
        resolvedAppearance={resolvedAppearance}
        onToggleAppearance={(event) => {
          const rect = event.currentTarget.getBoundingClientRect();
          changeAppearance(resolvedAppearance === "dark" ? "light" : "dark", {
            x: rect.left + rect.width / 2,
            y: rect.top + rect.height / 2,
          });
        }}
        onOpenPalette={() => setCommandOpen(true)}
        notifOpen={notifOpen}
        onToggleNotif={() => setNotifOpen((open) => !open)}
        unreadNotifCount={unreadNotifCount}
        pendingGateCount={pendingGateCount}
        pendingAcceptCount={reviews.length + decisions.length}
        runningThreadCount={runningThreadCount}
      />
      <div className={prismShell.main}>
        <div
          key={taskID || activeDeck}
          className={[cx("app-shell"), prismShell.deck].join(" ")}
        >
          {showConvSidebar && (
            <Sidebar
              open={navOpen}
              onToggleOpen={() => setNavOpen((open) => !open)}
              workspaces={navigationWorkspaces}
              threadsByWorkspace={threadsByWorkspace}
              activeWorkspaceID={workspaceID}
              activeThreadID={threadID}
              onSelectThread={(wsID, id) => {
                if (sidebarDrawer) setNavOpen(false);
                navigate(wsID, id, true, "", "conversation");
              }}
              onNewThread={(wsID) => {
                if (sidebarDrawer) setNavOpen(false);
                openCleanNewThread(wsID);
              }}
              onEditWorkspace={(ws) => {
                setWorkspaceID(ws.id);
                setModal({ kind: "edit-workspace" });
              }}
              onManageMembers={(ws) => {
                setWorkspaceID(ws.id);
                setModal({ kind: "agents" });
              }}
              onEditThread={(thread) =>
                setModal({ kind: "edit-thread", thread })
              }
              onRenameThread={(thread) =>
                setModal({ kind: "rename-thread", thread })
              }
              onToggleUnread={(thread) => void toggleThreadUnread(thread)}
              onDeleteThread={(thread) => void trashThread(thread)}
              onCreateWorkspace={() => setModal({ kind: "workspace" })}
            />
          )}
          <div
            className={cx(`backdrop ${panelOpen ? "open" : ""}`)}
            aria-hidden="true"
            onClick={() => setPanelOpen(false)}
          />
          <section className={cx("workspace-main")}>
            {showConvSidebar && (
              <ConversationHeader
                sidebarOpen={navOpen}
                onExpandSidebar={() => setNavOpen(true)}
                view={view}
                workspace={workspace}
                threadID={threadID}
                agents={agents}
                activeCandidates={activeCandidates}
                pendingChangedFiles={pendingChangedFiles}
                panelOpen={panelOpen}
                tab={tab}
                perspective={perspective}
                onPerspective={setPerspective}
                hiddenMessages={hiddenMessages}
                activeRunStatus={activeRunStatus}
                onScrollTop={() => scrollTimeline("top")}
                onScrollBottom={() => scrollTimeline("bottom")}
                onOpenTask={(id, anchor) =>
                  navigateTask(workspaceID, id, anchor)
                }
                onOpenArtifact={openArtifact}
                onConvertToTask={active ? undefined : convertToTask}
                onRefreshThread={refreshTimeline}
                pendingPermissionCount={permissions.pending.length}
                onAdjustBudget={(id) =>
                  setModal({ kind: "task-budget", taskID: id })
                }
                onEditThread={() => setModal({ kind: "edit-thread" })}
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
            {error && !showConvSidebar && activeDeck !== "home" && (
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
                data-view={activeDeck === "home" ? "home" : undefined}
              >
                <div className={cx("timeline-wrap")}>
                  <div
                    className={cx("timeline")}
                    data-testid="conversation-timeline"
                    data-view={taskID ? "task-detail" : activeDeck}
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
                        notificationFocus={notificationFocus}
                        agents={agents}
                        globalAgents={globalAgents}
                        workspaceName={workspace?.name}
                        autoApplyOnAccept={
                          settings?.auto_apply_on_accept ?? true
                        }
                        autoCommitOnAccept={
                          settings?.auto_commit_on_accept ?? true
                        }
                        onOpenThread={(id) =>
                          navigate(workspaceID, id, true, "", "conversation")
                        }
                        onOpenTask={(id) => navigate(workspaceID, "", true, id)}
                        onBack={() =>
                          navigate(workspaceID, "", true, "", "tasks")
                        }
                        onOpenArtifact={openArtifact}
                        onAccepted={(label) => {
                          triggerGemBurst(label, "emerald");
                          void refreshTaskIndex();
                          void loadNotifications();
                          pushToast({
                            kind: "gem",
                            title: t(
                              "已验收并凝结宝石",
                              "Accepted & crystallized gem",
                            ),
                            detail: label,
                            openDrawerOnClick: true,
                          });
                        }}
                      />
                    ) : activeDeck === "tasks" ? (
                      <TaskBoardPage
                        onBoardChange={updateBoard}
                        onOpenArtifact={openArtifact}
                        defaultWorkspaceID={workspaceID}
                        onOpenThread={(ws, id) =>
                          navigate(ws, id, true, "", "conversation")
                        }
                        onOpenTask={(ws, id, anchor) => {
                          const title = document.activeElement;
                          navigateTask(ws, id, anchor);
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
                    ) : activeDeck === "insights" ? (
                      <InsightsPage
                        tab={insightsTab}
                        onTab={(next) => {
                          setInsightsTab(next);
                          navigate(workspaceID, "", true, "", next);
                        }}
                        settingsTab={settingsTab}
                        workspaceID={workspaceID}
                        agents={globalAgents.length ? globalAgents : agents}
                        globalAgents={globalAgents}
                        system={system}
                        setSystem={setSystem}
                        lock={lock}
                        settings={settings}
                        saveSettings={(value, options) =>
                          patchSettings(value, options)
                        }
                        refreshSettings={refreshSettings}
                        saveAgent={async (value) => {
                          const saved = await saveGlobalAgent(
                            value.id,
                            value,
                            value.revision,
                          );
                          await loadGlobalAgents();
                          if (workspaceID) await loadMembers(workspaceID);
                          return saved;
                        }}
                        deleteAgent={async (agent) => {
                          await deleteGlobalAgent(agent.id, agent.revision);
                          await loadGlobalAgents().catch(() => {});
                          if (workspaceID)
                            await loadMembers(workspaceID).catch(() => {});
                          setView((current) => {
                            if (
                              !current ||
                              !current.thread.agent_ids?.includes(agent.id)
                            )
                              return current;
                            const agentIDs = current.thread.agent_ids.filter(
                              (id) => id !== agent.id,
                            );
                            return {
                              ...current,
                              thread: {
                                ...current.thread,
                                agent_ids: agentIDs,
                                coordinator_id:
                                  current.thread.coordinator_id === agent.id
                                    ? (agentIDs[0] ?? "")
                                    : current.thread.coordinator_id,
                                revision: current.thread.revision + 1,
                              },
                            };
                          });
                          await getSettings()
                            .then(setSettings)
                            .catch(() => {});
                        }}
                        onTrashChanged={() => loadAllThreads(workspaces)}
                        appearance={appearance}
                        onAppearance={changeAppearance}
                        executionMode={mode}
                        onExecutionModeChange={changeExecutionMode}
                        permissionLoading={globalSettings.loading}
                        permissionError={globalSettings.error}
                        permissionThreadID={threadID}
                        permissionThreadTitle={view?.thread.title}
                        onOpenThread={(ws, id) =>
                          navigate(
                            ws || workspaceID,
                            id,
                            true,
                            "",
                            "conversation",
                          )
                        }
                        onOpenTask={(ws, id) => navigate(ws, "", true, id)}
                      />
                    ) : activeDeck === "studio" ? (
                      <StudioPage
                        key={workspaceID}
                        workspaces={navigationWorkspaces}
                        workspaceID={workspaceID}
                        onWorkspace={(id) =>
                          switchWorkspaceWithToast(id, "studio")
                        }
                        onOpenThread={(ws, id) =>
                          navigate(ws, id, true, "", "conversation")
                        }
                        onDispatch={sendStudioCommand}
                        onPetCat={petCatToast}
                      />
                    ) : activeDeck === "home" ? (
                      workspace ? (
                        <ProjectHome
                          key={workspace.id}
                          workspace={workspace}
                          workspaces={navigationWorkspaces}
                          onSelectWorkspace={(id) =>
                            switchWorkspaceWithToast(id, "home")
                          }
                          crew={available}
                          threads={threadsByWorkspace[workspace.id] ?? threads}
                          pending={pendingThreads}
                          reviews={reviews}
                          decisions={decisions}
                          activeTasks={activeTasks}
                          activeCount={activeTasks.length}
                          onOpenArtifact={openArtifact}
                          onOpenTask={navigateTask}
                          onOpenThread={(ws, id) =>
                            navigate(ws, id, true, "", "conversation")
                          }
                          onQuickCreate={async (name, description) => {
                            const created = await saveWorkspace(undefined, {
                              name,
                              description,
                              root: "",
                            });
                            setWorkspaces((current) => [
                              created,
                              ...current.filter((ws) => ws.id !== created.id),
                            ]);
                            navigate(created.id, "", true, "", "home");
                          }}
                          onCreate={() => setModal({ kind: "workspace" })}
                          onPick={pickStarter}
                          onOpenTasks={() =>
                            navigate(workspace.id, "", true, "", "tasks")
                          }
                          onEditWorkspace={() =>
                            setModal({ kind: "edit-workspace" })
                          }
                          onPetCat={petCatToast}
                        >
                          {composer}
                        </ProjectHome>
                      ) : (
                        <Welcome
                          crew={available.length ? available : globalAgents}
                          onCreate={() => setModal({ kind: "workspace" })}
                          onPick={pickStarter}
                          onPetCat={petCatToast}
                        >
                          {composer}
                        </Welcome>
                      )
                    ) : (
                      !threadID && (
                        <div
                          className="cg-stagger"
                          style={{
                            minHeight: "48vh",
                            display: "flex",
                            flexDirection: "column",
                            alignItems: "center",
                            justifyContent: "center",
                            textAlign: "center",
                            gap: 10,
                            padding: "32px 16px",
                          }}
                        >
                          <div
                            style={{
                              width: 68,
                              height: 68,
                              filter: "var(--cat-head-shadow)",
                              marginBottom: 4,
                            }}
                          >
                            <CatPortrait
                              preset="ragdoll"
                              size={68}
                              transparent
                            />
                          </div>
                          <h2
                            style={{
                              margin: 0,
                              fontFamily: "var(--font-prism-display)",
                              fontSize: 21,
                              fontWeight: 700,
                              letterSpacing: "-0.02em",
                              color: "var(--ink-primary)",
                            }}
                          >
                            {workspace
                              ? t(
                                  `在「${workspace.name}」开始新会话`,
                                  `Start a conversation in “${workspace.name}”`,
                                )
                              : t("开始一个新会话", "Start a new conversation")}
                          </h2>
                          <p
                            style={{
                              margin: 0,
                              fontSize: 13.5,
                              color: "var(--ink-secondary)",
                              maxWidth: 440,
                            }}
                          >
                            {workspace
                              ? t(
                                  "输入问题或任务目标即可唤醒团队，支持输入 @ 点名某只猫猫成员接力。",
                                  "Type a goal below to wake the team, or @mention a specific cat agent.",
                                )
                              : t(
                                  "在左侧选择或创建一个工作空间后开始。",
                                  "Select or create a workspace to begin.",
                                )}
                          </p>
                        </div>
                      )
                    )}
                    <ConversationTimeline
                      view={view}
                      turns={visibleTurns}
                      turnOffset={turnOffset}
                      earlierTurns={earlierTurns}
                      onRevealEarlier={revealEarlier}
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
                      pendingStepIDs={pendingStepIDs}
                      messageCursor={messageCursor}
                      messagePaging={messagePaging}
                      onBrowseMessages={browseMessages}
                      onRefreshThread={refreshTimeline}
                      onSetModal={setModal}
                      onOpenMedia={openMedia}
                      onOpenArtifact={openArtifact}
                      onOpenSource={openSource}
                      onRetry={retry}
                      onResume={resume}
                      onStop={stopRun}
                      threadLearning={threadLearning}
                      onEditMessage={editMessage}
                      onOpenThread={openTimelineThread}
                      onRefreshThreadLearning={refreshThreadLearning}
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
                      <Icon name="down" size={14} />{" "}
                      {t("有新消息", "New messages")}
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
                      reviewRequested={permissions.reviewRequested}
                      phone={phone}
                      agents={agents}
                      onDecide={decidePermission}
                      onDismiss={permissions.dismiss}
                      onReview={permissions.review}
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
                  (threadID || activeDeck === "conversation") &&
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
            workspace={workspace}
            workspaceID={workspaceID}
            agents={agents}
            globalAgents={globalAgents}
            view={view}
            settings={settings}
            artifact={artifact}
            threads={threads}
            navigate={navigate}
            loadSpaces={loadSpaces}
            loadMembers={loadMembers}
            loadThreads={loadThreads}
            setView={setView}
            setArtifactRef={setArtifactRef}
            setPanelOpen={setPanelOpen}
            setError={setError}
            openSource={openSource}
            saveFeedback={saveFeedback}
            onThreadRenamed={(title) =>
              pushToast({
                kind: "ok",
                title: t("已更新会话信息", "Conversation updated"),
                detail: title || undefined,
              })
            }
            lightbox={lightbox}
            closeLightbox={closeLightbox}
            onOpenMedia={openMedia}
          />
        </div>
      </div>
      <NotificationDrawer
        open={notifOpen}
        items={notifications}
        unreadCount={unreadNotifCount}
        onClose={() => setNotifOpen(false)}
        onMarkRead={(id) => {
          void markNotificationRead(id)
            .then(() => loadNotifications())
            .catch(() => {});
        }}
        onMarkAllRead={() => {
          void markAllNotificationsRead()
            .then(() => loadNotifications())
            .catch(() => {});
        }}
        onClearAll={() => {
          void clearNotifications()
            .then(() => loadNotifications())
            .catch(() => {});
        }}
        onAction={(item) => {
          if (!item.read) {
            void markNotificationRead(item.id)
              .then(() => loadNotifications())
              .catch(() => {});
          }
          setNotifOpen(false);
          const { thread, task, focus } = notificationDestination(item);
          navigate(
            item.workspace_id || workspaceID,
            thread,
            true,
            task,
            thread ? "conversation" : undefined,
            focus,
          );
        }}
      />
      <GemBurstOverlay event={gemBurst} />
      <ToastStack
        toasts={toasts}
        notifOpen={notifOpen}
        onDismiss={(id) => setToasts((prev) => prev.filter((t) => t.id !== id))}
        onOpenDrawer={() => setNotifOpen(true)}
      />
      <CommandPalette
        tasks={taskIndex}
        onSelectTask={navigateTask}
        open={commandOpen}
        workspaces={navigationWorkspaces}
        threadsByWorkspace={threadsByWorkspace}
        onClose={() => setCommandOpen(false)}
        onSelectDeck={(deck, nextInsightsTab) => {
          if (deck === "insights" && nextInsightsTab) {
            setInsightsTab(nextInsightsTab);
            navigate(workspaceID, "", true, "", nextInsightsTab);
            return;
          }
          if (deck === "conversation") {
            const target =
              threadID ||
              (threadsByWorkspace[workspaceID] ?? threads)[0]?.id ||
              "";
            navigate(workspaceID, target, true, "", "conversation");
            return;
          }
          navigate(workspaceID, "", true, "", deck);
        }}
        onSelectWorkspace={(wsID) => switchWorkspaceWithToast(wsID, "home")}
        onSelectThread={(wsID, id) =>
          navigate(wsID, id, true, "", "conversation")
        }
      />
    </div>
  );
  return shell;
}
