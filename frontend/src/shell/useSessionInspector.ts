import { useEffect, useMemo, useState } from "react";
import {
  desktopCall,
  connectionForHost,
  errorText,
  labels,
  readyConnectionsForHost,
  type ConnectionSummary,
  type Host,
  type TerminalView,
} from "../api";
import {
  getTerminalHandle,
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
  usePreferencesStore,
} from "../app/state/coreStore";
import {
  useActiveHost,
  useActiveSession,
  useActiveTerminal,
  useNavigationStore,
  useSessionActions,
  useSessionsStore,
} from "../app/state/tabsStore";
import { message } from "../shared/i18n";

export function useSessionInspector() {
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const {
    action,
    connectHost,
    expandHostConnection,
    openTrustForHost,
    openMfaForHost,
    refresh,
  } = useCoreActions();
  const busyKeys = useFeedbackStore((s) => s.busyKeys);
  const copyText = useFeedbackStore((s) => s.copyText);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const termFontSize = usePreferencesStore((s) => s.termFontSize);
  const adjustTermFontSize = usePreferencesStore((s) => s.adjustTermFontSize);
  const isHostBusy = (hostID: string, connID?: string) =>
    busyKeys.has(`host:${hostID}`) ||
    (connID ? busyKeys.has(`conn:${connID}`) : false);
  const activeSession = useActiveSession();
  const activeTerminal = useActiveTerminal();
  const activeHost = useActiveHost();
  const setDockMode = useNavigationStore((s) => s.setDockMode);
  const openPrivacy = useNavigationStore((s) => s.openPrivacy);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const openHostFiles = useSessionsStore((s) => s.openHostFiles);
  const openHostTools = useSessionsStore((s) => s.openHostTools);
  const { openNewTerminal } = useSessionActions();

  const [confirmAuto, setConfirmAuto] = useState(false);
  const [grantMinutes, setGrantMinutes] = useState(15);
  const [grantScope, setGrantScope] = useState<"all" | "inspect">("all");
  const [inspectKinds, setInspectKinds] = useState<string[]>([
    "disk",
    "memory",
    "service",
    "pulse",
  ]);
  const [confirmGrant, setConfirmGrant] = useState(false);
  const [connsOpen, setConnsOpen] = useState(false);
  const [connSummaries, setConnSummaries] = useState<ConnectionSummary[]>([]);
  const [connPollError, setConnPollError] = useState("");
  const [now, setNow] = useState(() => Date.now());

  const recentJobs = useMemo(
    () =>
      (snapshot?.jobs ?? [])
        .filter((j) => j.host_id === activeHost?.id)
        .slice(0, 4),
    [snapshot?.jobs, activeHost?.id],
  );

  useEffect(() => {
    setConfirmAuto(false);
    setConfirmGrant(false);
    setGrantScope("all");
    setConnsOpen(false);
    setConnSummaries([]);
    setConnPollError("");
  }, [activeHost?.id, activeSession?.id, activeTerminal?.id]);

  const activeHostId = activeHost?.id ?? "";
  const activeGrant = snapshot?.approval_grants?.find(
    (g) => g.host_id === activeHostId,
  );

  useEffect(() => {
    if (!activeGrant) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 5000);
    return () => clearInterval(timer);
  }, [activeGrant?.id, activeGrant?.expires_at]);

  useEffect(() => {
    if (!connsOpen || !activeHostId) return;
    let alive = true;
    let timer: ReturnType<typeof setTimeout>;
    const tick = async () => {
      try {
        const rows = await desktopCall(
          "ConnectionSummaries",
          activeHostId,
        );
        if (alive) {
          setConnSummaries(rows ?? []);
          setConnPollError("");
        }
      } catch (err) {
        if (alive) setConnPollError(errorText(err));
      } finally {
        if (alive) timer = setTimeout(() => void tick(), 1500);
      }
    };
    void tick();
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [connsOpen, activeHostId]);

  const conn = activeHost ? connectionForHost(snapshot?.connections ?? [], activeHost?.id) : undefined;
  const hostConns = (snapshot?.connections ?? []).filter(
    (c) => c.host_id === activeHost?.id,
  );
  const readyConns = readyConnectionsForHost(
    snapshot?.connections ?? [],
    activeHost?.id ?? "",
  );
  const jumpHost = activeHost?.jump_host_id
    ? hostMap.get(activeHost?.jump_host_id)
    : undefined;
  const dependents = (snapshot?.hosts ?? []).filter(
    (h) => h.jump_host_id === activeHost?.id,
  ).length;
  const grant = activeGrant;
  const busy = activeHost ? isHostBusy(activeHost.id, conn?.id) : false;

  const activeTerm: TerminalView | undefined = activeTerminal;
  const termHandle = activeTerm ? getTerminalHandle(activeTerm.id) : undefined;

  const hasTrust = Boolean(
    conn && snapshot?.trust.some((t) => t.connection_id === conn.id),
  );
  const hasMfa = Boolean(
    conn && snapshot?.authentication?.some((a) => a.connection_id === conn.id),
  );

  const toggleAutoConnect = () => {
    if (!activeHost) return;
    const next = !activeHost.allow_ai_auto_connect;
    void action(`host:${activeHost.id}`, async () => {
      await desktopCall("SaveHost", {
        id: activeHost.id,
        name: activeHost.name,
        address: activeHost.address,
        port: activeHost.port,
        user: activeHost.user,
        password: "",
        policy: activeHost.policy,
        production: activeHost.production,
        allow_ai_auto_connect: next,
      });
      pushToast(
        next
          ? message("已为「{name}」开启 AI 按需自动连接", "Enabled AI on-demand auto-connect for \"{name}\"", { name: activeHost.name })
          : message("已为「{name}」关闭 AI 按需自动连接", "Disabled AI on-demand auto-connect for \"{name}\"", { name: activeHost.name }),
      );
    });
  };

  const setPolicy = (next: Host["policy"]) => {
    if (!activeHost) return;
    if (next === activeHost.policy) return;
    if (next === "auto" && activeHost.production && !confirmAuto) {
      setConfirmAuto(true);
      return;
    }
    setConfirmAuto(false);
    void action(`host:${activeHost.id}`, async () => {
      await desktopCall("SaveHost", {
        id: activeHost.id,
        name: activeHost.name,
        address: activeHost.address,
        port: activeHost.port,
        user: activeHost.user,
        password: "",
        policy: next,
        production: activeHost.production,
      });
      pushToast(message("AI 策略已切为 {policy}", "AI policy switched to {policy}", { policy: labels[next] }));
    });
  };

  return {
    action,
    connectHost,
    expandHostConnection,
    openTrustForHost,
    openMfaForHost,
    refresh,
    busyKeys,
    copyText,
    pushToast,
    termFontSize,
    adjustTermFontSize,
    activeSession,
    activeHost,
    setDockMode,
    openPrivacy,
    openHostTasks,
    openHostFiles,
    openHostTools,
    openNewTerminal,
    confirmAuto,
    setConfirmAuto,
    grantMinutes,
    setGrantMinutes,
    grantScope,
    setGrantScope,
    inspectKinds,
    setInspectKinds,
    confirmGrant,
    setConfirmGrant,
    connsOpen,
    setConnsOpen,
    connSummaries,
    setConnSummaries,
    connPollError,
    now,
    recentJobs,
    conn,
    hostConns,
    readyConns,
    jumpHost,
    dependents,
    grant,
    busy,
    activeTerm,
    termHandle,
    hasTrust,
    hasMfa,
    toggleAutoConnect,
    setPolicy,
  };
}
export type SessionInspectorModel = ReturnType<typeof useSessionInspector> & SessionInspectorProps & { activeHost: Host };
export interface SessionInspectorProps {
  onEditHost: (host: Host) => void;
  onAddViaJump: (jumpHost: Host) => void;
}
