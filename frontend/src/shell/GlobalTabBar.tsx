import { useApprovalQueue } from "../app/state/approvalQueue";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import { connectionForHost, isMac, type Host } from "../api";
import { useActiveTabScroll } from "./useActiveTabScroll";
import { Icon } from "../shared/ui/Icon";
import { useI18n } from "../shared/i18n";
import { useActiveWorkspace, useCoreDataStore } from "../app/state/coreStore";
import { useOverlayStore } from "../app/state/stores/overlayStore";
import {
  type HostSessionTab,
  useNavigationStore,
  useSessionActions,
  useSessionsStore,
} from "../app/state/tabsStore";

// Keep only the departing tab visible. Focus and shortcuts always use the live sessions.
function useTabExit(sessions: HostSessionTab[]) {
  const [previous, setPrevious] = useState(sessions);
  const exiting = useRef<HTMLDivElement>(null);
  const removed = previous.length === sessions.length + 1
    ? previous.findIndex((tab, index) => tab.id !== sessions[index]?.id)
    : -1;
  const closing = removed >= 0 && sessions.every((tab, index) =>
    tab.id === previous[index < removed ? index : index + 1].id,
  ) ? removed : -1;

  useLayoutEffect(() => {
    if (previous === sessions) return;
    const tab = exiting.current;
    if (!tab || window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      setPrevious(sessions);
      return;
    }
    const animation = tab.animate([
      { width: tab.offsetWidth + "px", minWidth: "0" },
      { width: "0", minWidth: "0", paddingInline: "0", marginRight: "calc(-1 * var(--tab-gap))", opacity: 0 },
    ], { duration: 140, easing: getComputedStyle(tab).getPropertyValue("--ease"), fill: "forwards" });
    animation.onfinish = () => setPrevious(sessions);
    return () => {
      animation.onfinish = null;
      animation.cancel();
    };
  }, [previous, sessions]);

  return { tabs: closing < 0 ? sessions : previous, closing, exiting };
}

export function GlobalTabBar({
  sidebarOpen,
  newTabSignal,
  onShowSidebar,
  onOpenPalette,
  onAddHost,
}: {
  sidebarOpen: boolean;
  newTabSignal?: number;
  onShowSidebar: () => void;
  onOpenPalette: () => void;
  onAddHost: () => void;
}) {
  const { t } = useI18n();
  const storeNewTabSignal = useOverlayStore((s) => s.newTabSignal);
  const effectiveNewTabSignal = newTabSignal ?? storeNewTabSignal;
  const pendingApprovals = useApprovalQueue();
  const snapshotConnections = useCoreDataStore((s) => s.snapshot?.connections);
  const snapshotHosts = useCoreDataStore((s) => s.snapshot?.hosts);
  const snapshotWorkspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const terminals = useCoreDataStore((s) => s.terminals);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const activeWorkspace = useActiveWorkspace();
  const mainView = useNavigationStore((s) => s.mainView);
  const dockMode = useNavigationStore((s) => s.dockMode);
  const toggleDock = useNavigationStore((s) => s.toggleDock);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const sessions = useSessionsStore((s) => s.sessions);
  const activeSessionId = useSessionsStore((s) => s.activeSessionId);
  const focusSession = useSessionsStore((s) => s.focusSession);
  const { requestCloseSession, focusOrOpenHost, openNewTerminal } =
    useSessionActions();

  const [newTabOpen, setNewTabOpen] = useState(false);
  const [newTabQuery, setNewTabQuery] = useState("");
  const menuSearchRef = useRef<HTMLInputElement>(null);
  const clusterTabs = useNavigationStore(s=>s.clusterTabs);
  const clusterId = useNavigationStore(s=>s.clusterId);
  const openCluster = useNavigationStore(s=>s.openCluster);
  const closeCluster = useNavigationStore(s=>s.closeCluster);
  const clusters = useCoreDataStore(s=>s.snapshot?.kube_bindings);
  const hostTabs = useActiveTabScroll(mainView === "session" ? activeSessionId : mainView==="cluster"?clusterId:undefined);
  const { tabs, closing, exiting } = useTabExit(sessions);
  const tabRefs = useRef<(HTMLDivElement | null)[]>([]);

  useEffect(() => {
    if (effectiveNewTabSignal > 0) {
      setNewTabQuery("");
      setNewTabOpen(true);
    }
  }, [effectiveNewTabSignal]);

  const pendingCount = pendingApprovals.length;
  const connections = snapshotConnections ?? [];
  const allHosts = snapshotHosts ?? [];
  const workspaces = snapshotWorkspaces ?? [];

  const hostWorkspaceName = useMemo(() => {
    const map = new Map<string, string>();
    for (const ws of workspaces) {
      for (const hid of ws.host_ids) {
        if (!map.has(hid)) map.set(hid, ws.name);
      }
    }
    return map;
  }, [workspaces]);

  const openSessionHostIds = useMemo(
    () => new Set(sessions.map((s) => s.hostId)),
    [sessions],
  );

  // Show project prefix on session tabs whenever open sessions span multiple projects
  // or a session belongs to a different project than the active sidebar workspace.
  const showProjectTagOnTabs = useMemo(() => {
    const names = new Set<string>();
    for (const s of sessions) {
      const ws = hostWorkspaceName.get(s.hostId);
      if (ws) names.add(ws);
    }
    if (names.size > 1) return true;
    if (activeWorkspace && sessions.some((s) => !activeWorkspace.host_ids.includes(s.hostId))) {
      return true;
    }
    return false;
  }, [sessions, hostWorkspaceName, activeWorkspace]);

  const { scopedHosts, otherHosts } = useMemo(() => {
    const q = newTabQuery.trim().toLocaleLowerCase();
    const filterHost = (h: Host) =>
      !q ||
      `${h.name} ${h.user}@${h.address}:${h.port} ${hostWorkspaceName.get(h.id) ?? ""}`
        .toLocaleLowerCase()
        .includes(q);
    const sortHosts = (list: Host[]) =>
      [...list].sort((a, b) => {
        const ra = connectionForHost(connections, a.id)?.state === "ready" ? 0 : 1;
        const rb = connectionForHost(connections, b.id)?.state === "ready" ? 0 : 1;
        if (ra !== rb) return ra - rb;
        const oa = openSessionHostIds.has(a.id) ? 0 : 1;
        const ob = openSessionHostIds.has(b.id) ? 0 : 1;
        return oa - ob;
      });
    if (!activeWorkspace) {
      return {
        scopedHosts: sortHosts(allHosts.filter(filterHost)),
        otherHosts: [] as Host[],
      };
    }
    const wsSet = new Set(activeWorkspace.host_ids);
    return {
      scopedHosts: sortHosts(allHosts.filter((h) => wsSet.has(h.id) && filterHost(h))),
      otherHosts: sortHosts(allHosts.filter((h) => !wsSet.has(h.id) && filterHost(h))),
    };
  }, [allHosts, connections, activeWorkspace, newTabQuery, hostWorkspaceName, openSessionHostIds]);

  const renderMenuHostItem = (h: Host) => {
    const state = connectionForHost(connections, h.id)?.state ?? "closed";
    const isReady = state === "ready";
    const isOpen = openSessionHostIds.has(h.id);
    const wsName = hostWorkspaceName.get(h.id);

    return (
      <div key={h.id} className="popover-host-row">
        <button
          type="button"
          role="menuitem"
          className="popover-item"
          style={{ flex: 1, minWidth: 0 }}
          onClick={() => {
            setNewTabOpen(false);
            if (isOpen) focusSession(h.id);
            else focusOrOpenHost(h, false);
          }}
        >
          <span
            style={{
              display: "inline-flex",
              alignItems: "center",
              gap: "7px",
              minWidth: 0,
              flex: 1,
            }}
          >
            <span className={`sdot ${state}`} />
            <span
              style={{
                overflow: "hidden",
                textOverflow: "ellipsis",
                whiteSpace: "nowrap",
                color: "var(--ink)",
              }}
            >
              {h.name}
            </span>
            {h.production && <span className="prod-dot" title={t("生产主机", "Production host")} />}
            {!activeWorkspace && wsName && (
              <span className="gtab-ws" title={wsName}>
                {wsName}
              </span>
            )}
          </span>
          <span
            style={{
              fontSize: "11px",
              color: isOpen ? "var(--accent)" : isReady ? "var(--live)" : "var(--ink-3)",
              flex: "none",
            }}
          >
            {isOpen ? t("切换会话", "Switch") : isReady ? t("打开会话", "Open") : t("连接", "Connect")}
          </span>
        </button>
        <button
          type="button"
          className="tb-icon"
          aria-label={t("查看 {name} 的 AI 任务", "View AI jobs for {name}", { name: h.name })}
          title={t("查看 AI 任务", "View AI jobs")}
          onClick={() => {
            setNewTabOpen(false);
            openHostTasks(h.id);
          }}
        >
          <Icon name="clock" className="sm" />
        </button>
        {isReady && (
          <button
            type="button"
            className="tb-icon"
            aria-label={t("在 {name} 新建终端", "New terminal on {name}", { name: h.name })}
            title={t("新建交互终端", "New terminal")}
            onClick={() => {
              setNewTabOpen(false);
              void openNewTerminal(h);
            }}
          >
            <Icon name="terminal" className="sm" />
          </button>
        )}
      </div>
    );
  };

  return (
    <header
      className={`tabbar ${sidebarOpen ? "" : "sidebar-is-collapsed"}`}
      aria-label={t("已打开会话栏", "Open sessions bar")}
    >
      {!sidebarOpen && (
        <div className="tabbar-collapsed-lead">
          <button
            type="button"
            className="tb-icon"
            aria-label={t("展开侧栏", "Show sidebar")}
            title={t("展开侧栏 ({key})", "Show sidebar ({key})", { key: isMac ? "⌘B" : "Ctrl+Shift+B" })}
            onClick={onShowSidebar}
          >
            <Icon name="panel" />
          </button>
        </div>
      )}

      <div className="tabbar-sessions">
        <div className="tabs-scroll" ref={hostTabs} role="tablist" aria-label={t("已打开连接", "Open connections")}>
          {tabs.map((session, position) => {
            const leaving = position === closing;
            const idx = closing >= 0 && position > closing ? position - 1 : position;
            const h = hostMap.get(session.hostId);
            const hostName = h?.name ?? session.hostId;
            const wsName = hostWorkspaceName.get(session.hostId);
            const conn = connectionForHost(connections, session.hostId);
            const hostTerms = terminals.filter((t) => t.host_id === session.hostId);
            const liveTerms = hostTerms.filter(
              (t) => t.state === "ready" || t.state === "opening",
            );
            const hasAiInput = hostTerms.some(
              (t) => t.state === "ready" && t.input_owner === "ai",
            );
            const hasAiTerm = hostTerms.some(
              (t) =>
                t.state === "ready" &&
                (t.created_by_ai || t.read_allowed),
            );
            const hostPending = pendingApprovals.filter(
              (item) => item.hostId === session.hostId,
            ).length;
            const isActive =
              mainView === "session" && session.id === activeSessionId;
            const dotState = hasAiInput
              ? "ai"
              : hostPending > 0
                ? "pending_approval"
                : conn?.state ?? (liveTerms.length > 0 ? "ready" : "closed");

            return (
              <div
                key={session.id}
                ref={leaving ? exiting : (el) => {
                  tabRefs.current[idx] = el;
                }}
                role={leaving ? undefined : "tab"}
                inert={leaving}
                tabIndex={isActive ? 0 : -1}
                aria-selected={isActive}
                className={`gtab ${isActive ? "active" : ""}`}
                title={`${wsName ? `[${wsName}] ` : ""}${hostName}${liveTerms.length ? t(" · {n} 个活跃终端", " · {n} active terminals", { n: liveTerms.length }) : ""}${idx < 9 ? ` (${isMac ? `⌘${idx + 1}` : `Alt+${idx + 1}`})` : ""}`}
                onClick={() => focusSession(session.hostId)}
                onKeyDown={(e) => {
                  if (e.target !== e.currentTarget) return;
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    focusSession(session.hostId);
                    return;
                  }
                  if (sessions.length < 2) return;
                  let nextIdx = -1;
                  if (e.key === "ArrowRight") nextIdx = (idx + 1) % sessions.length;
                  else if (e.key === "ArrowLeft") nextIdx = (idx - 1 + sessions.length) % sessions.length;
                  else if (e.key === "Home") nextIdx = 0;
                  else if (e.key === "End") nextIdx = sessions.length - 1;
                  if (nextIdx >= 0) {
                    e.preventDefault();
                    focusSession(sessions[nextIdx].hostId);
                    tabRefs.current[nextIdx]?.focus();
                  }
                }}
                onAuxClick={(e) => {
                  if (e.button === 1) {
                    e.preventDefault();
                    requestCloseSession(session.hostId);
                  }
                }}
              >
                <span className={`sdot ${dotState}`} />
                {showProjectTagOnTabs && wsName && (
                  <span className="gtab-ws">{wsName}</span>
                )}
                <span className="gtab-name">{hostName}</span>
                {!isActive && (hasAiInput ? (
                  <span className="gtab-ai" title={t("AI 正在持有交互终端输入权", "AI currently controls terminal input")}>
                    {t("AI输入", "AI input")}
                  </span>
                ) : hasAiTerm ? (
                  <span className="gtab-ai subtle" title={t("包含 AI 创建或只读终端", "Includes AI-created or AI read-only terminal")}>
                    AI
                  </span>
                ) : null)}
                {hostPending > 0 && (isActive || !hasAiInput) && (
                  <span className="gtab-ai num" title={t("{n} 个待审批", "{n} pending approvals", { n: hostPending })}>
                    {t("{n}待审", "{n} pending", { n: hostPending })}
                  </span>
                )}
                {h?.production && <span className="prod-dot" title={t("生产主机", "Production host")} />}
                <button
                  type="button"
                  className="gtab-close"
                  aria-label={t("关闭会话 {name}", "Close session {name}", { name: hostName })}
                  title={t("关闭主机会话标签", "Close host session tab")}
                  onClick={(e) => {
                    e.stopPropagation();
                    requestCloseSession(session.hostId);
                  }}
                >
                  <Icon name="close" className="sm" />
                </button>
              </div>
            );
          })}
          {clusterTabs.map(id=>{
            const b=clusters?.find(c=>c.id===id);
            if(!b)return null;
            const selected=mainView==="cluster"&&clusterId===id;
            const project=workspaces.find(ws=>ws.id===b.workspace_id)?.name;
            return <div key={id} className={selected?"gtab active":"gtab"} role="tab" aria-selected={selected}
              title={[project,b.context,id].join(" · ")} tabIndex={0}
              onClick={()=>openCluster(id)}
              onKeyDown={e=>{if(e.target===e.currentTarget&&(e.key==="Enter"||e.key===" ")){e.preventDefault();openCluster(id)}}}>
              <Icon name="cluster" className="sm"/>
              <span className="gtab-ws">{project}</span>
              <span className="gtab-name">{b.context}</span>
              <button className="gtab-close" aria-label={t("关闭集群标签","Close cluster tab")}
                onClick={e=>{e.stopPropagation();closeCluster(id)}}><Icon name="close" className="sm"/></button>
            </div>
          })}
        </div>

        <Popover.Root
          open={newTabOpen}
          onOpenChange={(open) => {
            if (open) setNewTabQuery("");
            setNewTabOpen(open);
          }}
        >
          <Popover.Trigger asChild>
            <button
              type="button"
              className={`${sessions.length+clusterTabs.length === 0 ? "tabbar-open-session" : "tb-icon tabbar-plus"} ${newTabOpen ? "active" : ""}`}
              aria-label={t("打开会话", "Open session")}
              aria-haspopup="menu"
              title={
                activeWorkspace
                  ? t("在项目「{name}」打开会话", "Open session in \"{name}\"", { name: activeWorkspace.name })
                  : t("选择主机打开会话", "Choose a host to open a session")
              }
            >
              <Icon name="plus" className={sessions.length+clusterTabs.length === 0 ? "sm" : ""} />
              {sessions.length + clusterTabs.length === 0 && (
                <span>
                  {activeWorkspace
                    ? t("打开 {name} 会话", "Open {name} session", { name: activeWorkspace.name })
                    : t("打开会话", "Open session")}
                </span>
              )}
            </button>
          </Popover.Trigger>

          <Popover.Portal>
            <Popover.Content
              side="bottom"
              align="start"
              sideOffset={4}
              collisionPadding={8}
              className="popover-menu radix-popover-surface"
              style={{
                minWidth: "284px",
                maxWidth: "340px",
              }}
              role="menu"
              aria-label={t("打开主机会话", "Open host session")}
              onOpenAutoFocus={(e) => {
                if (menuSearchRef.current) {
                  e.preventDefault();
                  menuSearchRef.current.focus();
                }
              }}
              onEscapeKeyDown={(e) => {
                if (e.isComposing || e.keyCode === 229) {
                  e.preventDefault();
                  return;
                }
                e.stopPropagation();
              }}
            >
              {allHosts.length > 6 && (
                <div style={{ padding: "2px 2px 6px" }}>
                  <div className="sb-filter-box">
                    <Icon name="search" className="sm" />
                    <input
                      ref={menuSearchRef}
                      aria-label={t("筛选要打开的主机", "Filter hosts to open")}
                      placeholder={t("搜索主机或项目…", "Search hosts or workspaces…")}
                      value={newTabQuery}
                      onChange={(e) => setNewTabQuery(e.target.value)}
                    />
                  </div>
                </div>
              )}

              <div className="popover-head">
                {activeWorkspace
                  ? t("项目「{name}」会话", "\"{name}\" sessions", { name: activeWorkspace.name })
                  : t("打开主机会话", "Open host session")}
              </div>
              <div style={{ maxHeight: "260px", overflowY: "auto" }}>
                {scopedHosts.map(renderMenuHostItem)}
                {scopedHosts.length === 0 && !otherHosts.length && (
                  <div className="popover-head" style={{ fontWeight: 400 }}>
                    {allHosts.length
                      ? t("没有匹配的主机", "No matching hosts")
                      : t("尚未添加主机", "No hosts added yet")}
                  </div>
                )}
                {otherHosts.length > 0 && (
                  <>
                    <div className="popover-sep" />
                    <div className="popover-head">{t("其他项目主机", "Other workspaces")}</div>
                    {otherHosts.map(renderMenuHostItem)}
                  </>
                )}
              </div>

              <div className="popover-sep" />
              <button
                type="button"
                role="menuitem"
                className="popover-item"
                onClick={() => {
                  setNewTabOpen(false);
                  onAddHost();
                }}
              >
                <span style={{ display: "inline-flex", alignItems: "center", gap: "7px" }}>
                  <Icon name="plus" className="sm" />
                  <span>
                    {activeWorkspace
                      ? t("添加主机到「{name}」…", "Add host to \"{name}\"…", { name: activeWorkspace.name })
                      : t("添加新主机…", "Add new host…")}
                  </span>
                </span>
              </button>
            </Popover.Content>
          </Popover.Portal>
        </Popover.Root>
      </div>

      {/* Far-right 3 quiet native toolbar icons */}
      <div className="tabbar-tools">
        <button
          type="button"
          className="tb-icon"
          aria-label={t("打开全局快速切换", "Open command palette")}
          title={t("快速跳转与命令面板 ({key})", "Quick jump & command palette ({key})", { key: isMac ? "⌘K" : "Ctrl+Shift+K" })}
          onClick={onOpenPalette}
        >
          <Icon name="search" />
        </button>
        <button
          type="button"
          className={`tb-icon ${dockMode === "approvals" ? "active" : ""}`}
          aria-label={
            pendingCount
              ? t("AI 待审批（{n}）", "AI approvals ({n})", { n: pendingCount })
              : t("AI 待审批", "AI approvals")
          }
          title={t("AI 审批队列 ({key})", "AI approval queue ({key})", { key: isMac ? "⌘⇧A" : "Ctrl Shift A" })}
          onClick={() => toggleDock("approvals")}
        >
          <Icon name="approval" />
          {pendingCount > 0 && (
            <span className="tb-badge num">{pendingCount}</span>
          )}
        </button>
        <button
          type="button"
          className={`tb-icon ${dockMode === "inspector" ? "active" : ""}`}
          aria-label={t("主机与会话检查器", "Host & session inspector")}
          title={t("主机与会话检查器 ({key})", "Host & session inspector ({key})", { key: isMac ? "⌘I" : "Ctrl+Shift+I" })}
          onClick={() => toggleDock("inspector")}
        >
          <Icon name="inspector" />
        </button>
      </div>
    </header>
  );
}
