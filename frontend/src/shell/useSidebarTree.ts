import { useCloseConnection } from "../features/hosts";
import { useApprovalQueue } from "../app/state/approvalQueue";
import { jobFeedSummary } from "../features/jobs";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  formatAICaller,
  jobName,
  type Host,
  type TerminalView,
  type Workspace,
} from "../api";
import {
  formatTerminalLabel,
  useActiveWorkspace,
  useCoreActions,
  useCoreDataStore,
  usePreferencesStore,
  useTerminalNamesStore,
} from "../app/state/coreStore";
import { useOverlayStore } from "../app/state/stores/overlayStore";
import {
  useActiveSession,
  useActiveTerminal,
  useNavigationStore,
  useSessionActions,
  useSessionsStore,
} from "../app/state/tabsStore";
import { groupByDateBucket } from "../shared/lib/timeGroups";
import { useI18n } from "../shared/i18n";

import type { PriorityItem, SidebarTreeProps } from "./sidebarTypes";
export function useSidebarTree({
  open,
  onToggleOpen,
  searchRef,
  filterOpenSignal,
  onAddConnection,
  onAddViaJump,
  onEditHost,
  onOpenHostInspector,
  onOpenWorkspaces,
  onStartResize,
  resizing,
}: SidebarTreeProps) {
  const { t } = useI18n();
  const pending = useApprovalQueue();
  const openApproval = useNavigationStore(s => s.openApproval);
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const terminals = useCoreDataStore((s) => s.terminals);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  const setActiveWorkspaceId = usePreferencesStore((s) => s.setActiveWorkspaceId);
  const activeWorkspace = useActiveWorkspace();
  const closeConnection = useCloseConnection();
  const { connectHost, openTrustForHost, openMfaForHost } =
    useCoreActions();
  const terminalNames = useTerminalNamesStore((s) => s.names);
  const getTerminalLabel = useCallback(
    (t: TerminalView) => formatTerminalLabel(t, terminalNames[t.id]),
    [terminalNames],
  );
  const mainView = useNavigationStore((s) => s.mainView);
  const selectedTaskJobId = useNavigationStore((s) => s.selectedTaskJobId);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const activeSession = useActiveSession();
  const activeTerminal = useActiveTerminal();
  const focusTerminal = useSessionsStore((s) => s.focusTerminal);
  const openHostFiles = useSessionsStore((s) => s.openHostFiles);
  const focusSession = useSessionsStore((s) => s.focusSession);
  const { openNewTerminal, focusOrOpenHost } = useSessionActions();

  const [viewMode, setViewMode] = useState<"projects" | "attention" | "activity">("projects");
  const [filterOpen, setFilterOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [expandedWs, setExpandedWs] = useState<Set<string>>(() =>
    activeWorkspaceId ? new Set([activeWorkspaceId]) : new Set(),
  );
  const [collapsedHosts, setCollapsedHosts] = useState<Set<string>>(() => new Set());
  const [ungroupedOpen, setUngroupedOpen] = useState(true);

  const toggleHostCollapsed = (hostId: string) => {
    setCollapsedHosts((prev) => {
      const next = new Set(prev);
      if (next.has(hostId)) next.delete(hostId);
      else next.add(hostId);
      return next;
    });
  };

  useEffect(() => {
    if (activeWorkspaceId) {
      setExpandedWs((prev) => {
        if (prev.has(activeWorkspaceId)) return prev;
        const next = new Set(prev);
        next.add(activeWorkspaceId);
        return next;
      });
    }
  }, [activeWorkspaceId]);

  const storeFilterOpenSignal = useOverlayStore((s) => s.filterOpenSignal);
  const effectiveFilterOpenSignal = filterOpenSignal ?? storeFilterOpenSignal;

  useEffect(() => {
    if (effectiveFilterOpenSignal > 0) {
      setFilterOpen(true);
      requestAnimationFrame(() => searchRef.current?.focus());
    }
  }, [effectiveFilterOpenSignal, searchRef]);

  const workspaces = snapshot?.workspaces ?? [];
  const clusterId = useNavigationStore(s=>s.clusterId);
  const bindings = snapshot?.kube_bindings;
  useEffect(()=>{
    const workspace=bindings?.find(b=>b.id===clusterId)?.workspace_id;
    if (mainView==="cluster" && workspace) {
      setExpandedWs(prev=>prev.has(workspace)?prev:new Set([...prev,workspace]));
    }
  },[clusterId,bindings,mainView]);
  const allHosts = snapshot?.hosts ?? [];

  // Map each host to its primary workspace name for right-side tags.
  const hostWorkspaceName = useMemo(() => {
    const map = new Map<string, string>();
    for (const ws of workspaces) {
      for (const hid of ws.host_ids) {
        if (!map.has(hid)) map.set(hid, ws.name);
      }
    }
    return map;
  }, [workspaces]);

  const pendingByHost = useMemo(() => {
    const map = new Map<string, number>();
    for (const { hostId } of pending) {
      if (hostId) map.set(hostId, (map.get(hostId) ?? 0) + 1);
    }
    return map;
  }, [pending]);

  const terminalsByHost = useMemo(() => {
    const map = new Map<string, TerminalView[]>();
    for (const t of terminals) {
      const list = map.get(t.host_id);
      if (list) list.push(t);
      else map.set(t.host_id, [t]);
    }
    return map;
  }, [terminals]);

  // Only actions that require a person belong in the inbox.
  const priorityItems = useMemo<PriorityItem[]>(() => {
    const list: PriorityItem[] = [];
    const seen = new Set<string>();
    const inScope = (hostId: string) => !activeWorkspaceId || Boolean(activeWorkspace?.host_ids.includes(hostId));

    for (const item of pending) {
      if (item.hostId && !inScope(item.hostId)) continue;
      if (item.kind === "job") seen.add(item.request.job_id);
      const who = formatAICaller(item.request.caller);
      list.push({
        id: "appr:" + item.key,
        title: item.title,
        tag: item.kind === "workspace" ? who : item.subtitle,
        dot: "pending_approval",
        summary: item.kind === "job"
          ? t("{who} 申请执行 · 等待人工审批", "{who} requested execution · Awaiting approval", { who })
          : item.kind === "workspace" ? item.request.session_id : who,
        run: () => openApproval(item.key),
      });
    }

    for (const c of snapshot?.connections ?? []) {
      if (c.state !== "awaiting_user_action" || !inScope(c.host_id)) continue;
      if (seen.has(`conn:${c.host_id}`)) continue;
      seen.add(`conn:${c.host_id}`);
      const h = hostMap.get(c.host_id);
      if (!h) continue;
      const hasTrust = snapshot?.trust.some((trItem) => trItem.connection_id === c.id);
      const hasMfa = snapshot?.authentication?.some(
        (a) => a.connection_id === c.id,
      );
      list.push({
        id: `auth:${c.id}`,
        title: h.name,
        tag: hostWorkspaceName.get(h.id) ?? t("连接", "Conn"),
        dot: "awaiting_user_action",
        summary: hasTrust
          ? t("等待核对主机指纹后继续连接", "Waiting to verify host fingerprint")
          : hasMfa
            ? t("等待完成交互式 MFA 认证", "Waiting to complete interactive MFA")
            : t("需要输入登录密码或私钥口令", "Password or key passphrase required"),
        run: () => {
          if (hasTrust) openTrustForHost(h.id);
          else if (hasMfa) openMfaForHost(h.id);
          else void connectHost(h, { autoOpenTerminal: true });
        },
      });
    }

    for (const term of terminals) {
      if (term.state !== "ready" || term.control_mode !== "human_assisting" || !inScope(term.host_id)) continue;
      const h = hostMap.get(term.host_id);
      list.push({
        id: `handoff:${term.id}`,
        title: `${h?.name ?? term.host_id} · ${getTerminalLabel(term)}`,
        tag: hostWorkspaceName.get(term.host_id) ?? t("终端", "Terminal"),
        dot: "awaiting_user_action",
        summary: t("人工处理中 · 完成后交还 AI", "Human assistance in progress · Hand back to AI when ready"),
        run: () => focusTerminal(term.id),
      });
    }

    for (const j of snapshot?.jobs ?? []) {
      if (j.state !== "unknown" || j.resolved_manually || !inScope(j.host_id) || seen.has(j.job_id)) continue;
      seen.add(j.job_id);
      const h = hostMap.get(j.host_id);
      list.push({
        id: `unk:${j.job_id}`,
        title: jobName(j),
        tag: h?.name ?? "",
        dot: "unknown",
        summary: jobFeedSummary(j),
        run: () => openHostTasks(j.host_id, j.job_id),
      });
    }

    return list;
  }, [
    t,
    activeWorkspace,
    activeWorkspaceId,
    pending,
    openApproval,
    snapshot?.connections,
    snapshot?.trust,
    snapshot?.authentication,
    snapshot?.jobs,
    terminals,
    hostMap,
    hostWorkspaceName,
    getTerminalLabel,
    openTrustForHost,
    openMfaForHost,
    connectHost,
    focusTerminal,
    openHostTasks,
  ]);

  const q = query.trim().toLocaleLowerCase();

  const filteredPriorityItems = useMemo(() => {
    if (!q) return priorityItems;
    return priorityItems.filter((item) =>
      `${item.title} ${item.tag} ${item.summary}`.toLocaleLowerCase().includes(q),
    );
  }, [priorityItems, q]);

  const attentionBadgeTone = useMemo<"warn" | "danger" | "accent">(() => {
    if (priorityItems.some((i) => i.dot === "pending_approval" || i.dot === "awaiting_user_action")) {
      return "warn";
    }
    if (priorityItems.some((i) => i.dot === "unknown")) {
      return "danger";
    }
    return "accent";
  }, [priorityItems]);

  const { projectEntries, ungroupedHosts } = useMemo(() => {
    const matches = (h: Host, wsName = "") =>
      !q ||
      `${h.name} ${h.user}@${h.address}:${h.port} ${wsName}`
        .toLocaleLowerCase()
        .includes(q);

    const assigned = new Set<string>();
    const entries: { workspace: Workspace; hosts: Host[]; clusters: NonNullable<typeof bindings>; pendingCount: number }[] = [];

    for (const ws of workspaces) {
      const wsHosts = ws.host_ids
        .map((id) => allHosts.find((h) => h.id === id))
        .filter((h): h is Host => Boolean(h));
      for (const h of wsHosts) assigned.add(h.id);
      const visibleHosts = wsHosts.filter((h) => matches(h, ws.name));
      const wsNameMatch = !q || ws.name.toLocaleLowerCase().includes(q);
      const clusters=(bindings??[]).filter(b=>b.workspace_id===ws.id &&
        (wsNameMatch || ["kubernetes", "k8s", b.context, b.id, ...(b.namespaces??[])].join(" ").toLocaleLowerCase().includes(q)));
      if (wsNameMatch || visibleHosts.length > 0 || clusters.length > 0) {
        const pendingCount = wsHosts.reduce(
          (acc, h) => acc + (pendingByHost.get(h.id) ?? 0),
          0,
        );
        entries.push({
          workspace: ws,
          hosts: visibleHosts, clusters,
          pendingCount:pendingCount+(snapshot?.pending_kube?.filter(r=>r.query.workspace_id===ws.id).length??0),
        });
      }
    }

    const ungrouped = allHosts.filter(
      (h) => !assigned.has(h.id) && matches(h, t("未归属主机", "Ungrouped hosts")),
    );

    return {
    projectEntries: entries,
    ungroupedHosts: ungrouped,
  };
  }, [t, workspaces, allHosts, q, pendingByHost,bindings,snapshot?.pending_kube]);

  // Activity timeline view (grouped by 今天 / 昨天 / 更早)
  const activityGroups = useMemo(() => {
    const wsSet = activeWorkspaceId ? new Set(activeWorkspace?.host_ids ?? []) : null;
    const recent = [...(snapshot?.jobs ?? [])]
      .filter((j) => {
        if (wsSet && !wsSet.has(j.host_id)) return false;
        if (!q) return true;
        const h = hostMap.get(j.host_id);
        const wsName = hostWorkspaceName.get(j.host_id) ?? "";
        return `${jobName(j)} ${j.caller} ${h?.name ?? ""} ${wsName}`
          .toLocaleLowerCase()
          .includes(q);
      })
      .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))
      .slice(0, 40);
    return groupByDateBucket(recent, (j) => j.created_at);
  }, [snapshot?.jobs, activeWorkspace, activeWorkspaceId, q, hostMap, hostWorkspaceName]);

  const activeHostId =
    mainView === "session" && activeSession ? activeSession.hostId : "";

  const toggleProjectExpanded = (ws: Workspace) => {
    setExpandedWs((prev) => {
      const next = new Set(prev);
      if (next.has(ws.id)) next.delete(ws.id);
      else next.add(ws.id);
      return next;
    });
  };

  const toggleProjectScope = (ws: Workspace) => {
    if (activeWorkspaceId === ws.id) {
      setActiveWorkspaceId("");
    } else {
      setActiveWorkspaceId(ws.id);
      setExpandedWs((prev) => {
        if (prev.has(ws.id)) return prev;
        const next = new Set(prev);
        next.add(ws.id);
        return next;
      });
    }
  };

  return {
    open,
    onToggleOpen,
    searchRef,
    onAddConnection,
    onAddViaJump,
    onEditHost,
    onOpenHostInspector,
    onOpenWorkspaces,
    onStartResize,
    resizing,
    snapshot,
    terminals,
    hostMap,
    activeWorkspaceId,
    activeWorkspace,
    setActiveWorkspaceId,
    openTrustForHost,
    openMfaForHost,
    closeConnection,
    getTerminalLabel,
    mainView,
    selectedTaskJobId,
    openHostTasks,
    activeTerminal,
    focusTerminal,
    openHostFiles,
    focusSession,
    openNewTerminal,
    focusOrOpenHost,
    viewMode,
    setViewMode,
    filterOpen,
    setFilterOpen,
    query,
    setQuery,
    expandedWs,
    collapsedHosts,
    ungroupedOpen,
    setUngroupedOpen,
    toggleHostCollapsed,
    workspaces,
    allHosts,
    hostWorkspaceName,
    pendingByHost,
    terminalsByHost,
    priorityItems,
    q,
    filteredPriorityItems,
    attentionBadgeTone,
    projectEntries,
    ungroupedHosts,
    activityGroups,
    activeHostId,
    toggleProjectExpanded,
    toggleProjectScope,
  };
}
export type SidebarTreeModel = ReturnType<typeof useSidebarTree>;
