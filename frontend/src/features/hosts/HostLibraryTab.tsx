import { useCloseConnection } from "./useCloseConnection";
import { SearchInput, Toolbar } from "../../shared/patterns";
import { Button, ButtonBase, LinkButton, Segment, SegmentedControl } from "../../shared/ui/Controls";
import { KubeConnection } from "../kube";
import { AddConnectionMenu } from "./AddConnectionMenu";
import { useMemo, useState } from "react";
import {
  authMethodLabel,
  connectionForHost,
  hostPolicyLabel,
  labels,
  type Host,
} from "../../api";
import { ActionMenu } from "../../shared/ui/ActionMenu";
import { ConnectionStateLabel } from "./ConnectionStateLabel";
import { EmptyState } from "../../shared/patterns/EmptyState";
import { Icon } from "../../shared/ui/Icon";
import { useI18n } from "../../shared/i18n";
import type { SettingsTab } from "../../app/state/stores/overlayStore";
import {
  useActiveWorkspace,
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
  usePreferencesStore,
} from "../../app/state/coreStore";
import {
  useNavigationStore,
  useSessionActions,
  useSessionsStore,
} from "../../app/state/tabsStore";

export function HostLibraryTab({
  visible,
  onAddConnection,
  onEditHost,
  onOpenHostInspector,
  onOpenWorkspaces,
  onOpenSettings,
}: {
  visible: boolean;
  onAddConnection: (kind: "ssh" | "kube") => void;
  onAddViaJump?: (jump: Host) => void;
  onEditHost: (host: Host) => void;
  onOpenHostInspector: (host: Host) => void;
  onOpenWorkspaces: (mode: "new" | "edit", workspaceId?: string) => void;
  onOpenSettings: (tab?: SettingsTab) => void;
}) {
  const { t, locale } = useI18n();
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const activeWorkspace = useActiveWorkspace();
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  const setActiveWorkspaceId = usePreferencesStore((s) => s.setActiveWorkspaceId);
  const closeConnection = useCloseConnection();
  const { connectHost, openTrustForHost, openMfaForHost } =
    useCoreActions();
  const busyKeys = useFeedbackStore((s) => s.busyKeys);
  const isHostBusy = (hostID: string, connID?: string) =>
    busyKeys.has(`host:${hostID}`) ||
    (connID ? busyKeys.has(`conn:${connID}`) : false);
  const selectedHostForLibrary = useNavigationStore(
    (s) => s.selectedHostForLibrary,
  );
  const setSelectedHostForLibrary = useNavigationStore(
    (s) => s.setSelectedHostForLibrary,
  );
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const openAISetup = useNavigationStore((s) => s.openAISetup);
  const openHostFiles = useSessionsStore((s) => s.openHostFiles);
  const focusSession = useSessionsStore((s) => s.focusSession);
  const { focusOrOpenHost } = useSessionActions();

  const [search, setSearch] = useState("");
  const [scope, setScope] = useState<"all" | "connected" | "production" | "clusters" | "ssh">("all");

  const allHosts = snapshot?.hosts ?? [];
  const hosts = useMemo(() => {
    if (!activeWorkspace) return activeWorkspaceId ? [] : allHosts;
    const set = new Set(activeWorkspace.host_ids);
    return allHosts.filter((h) => set.has(h.id));
  }, [allHosts, activeWorkspace, activeWorkspaceId]);
  const connections = snapshot?.connections ?? [];
  const openCluster = useNavigationStore((s) => s.openCluster);
  const projects = new Map(snapshot?.workspaces?.map((ws) => [ws.id, ws.name]));
  const clusters = (snapshot?.kube_bindings ?? []).filter(
    (b) => projects.has(b.workspace_id) && (!activeWorkspaceId || b.workspace_id === activeWorkspace?.id),
  );
  const total = hosts.length + clusters.length;
  const query = search.trim().toLocaleLowerCase();
  const clusterRows = scope === "all" || scope === "clusters"
    ? clusters.filter((b) => ["Kubernetes", "k8s", b.context, b.id, projects.get(b.workspace_id), ...(b.namespaces ?? [])]
        .some((value) => value?.toLocaleLowerCase().includes(query)))
    : [];

  const readySet = useMemo(() => {
    const s = new Set<string>();
    for (const c of connections) if (c.state === "ready") s.add(c.host_id);
    return s;
  }, [connections]);

  const trustHostSet = useMemo(() => {
    const s = new Set<string>();
    for (const t of snapshot?.trust ?? []) {
      const c = connections.find((x) => x.id === t.connection_id);
      if (c?.state === "awaiting_user_action") s.add(c.host_id);
    }
    return s;
  }, [snapshot?.trust, connections]);

  const mfaHostSet = useMemo(() => {
    const s = new Set<string>();
    for (const a of snapshot?.authentication ?? []) {
      const c = connections.find((x) => x.id === a.connection_id);
      if (c) s.add(c.host_id);
    }
    return s;
  }, [snapshot?.authentication, connections]);

  const filtered = useMemo(() => {
    if (scope === "clusters") return [];
    return hosts.filter((h) => {
      if (scope === "connected" && !readySet.has(h.id)) return false;
      if (scope === "production" && !h.production) return false;
      if (!query) return true;
      return `${h.name} ${h.user}@${h.address}:${h.port}`.toLocaleLowerCase().includes(query);
    });
  }, [hosts, scope, readySet, query]);

  const [selectedClusterId, setSelectedClusterId] = useState("");
  const clusterSelected = clusterRows.find(b => b.id === selectedClusterId);
  function selectHost(id: string) {
    setSelectedClusterId("");
    setSelectedHostForLibrary(id);
  }
  const selected = useMemo(
    () => filtered.find((h) => h.id === selectedHostForLibrary) ?? filtered[0],
    [filtered, selectedHostForLibrary],
  );

  return (
    <div className="page-wrap host-library" hidden={!visible} aria-label={t("连接库", "Connection Library")}>
      <Toolbar layout="header" className="page-head">
        <Toolbar className="lib-heading">
          <h1 className="page-title">{t("连接库", "Connection Library")}</h1>
          {activeWorkspace && (
            <div className="lib-scope">
              <Button variant="plain" size="xs" className="lib-project" title={activeWorkspace.name}
                aria-label={t("编辑项目 {name}", "Edit workspace {name}", { name: activeWorkspace.name })}
                onClick={() => onOpenWorkspaces("edit", activeWorkspace.id)}>
                <Icon name="folder" className="sm" />
                <span>{activeWorkspace.name}</span>
                <Icon name="edit" className="sm" />
              </Button>
              <LinkButton
                onClick={() => setActiveWorkspaceId("")}
              >
                {t("切换到全部连接", "Show all connections")}
              </LinkButton>
            </div>
          )}
        </Toolbar>
        <Toolbar className="lib-commands">
          <Button data-tour="host-transfer" onClick={() => onOpenSettings("transfer")}>
            {t("导入与导出", "Import & Export")}
          </Button>
          <AddConnectionMenu onAdd={onAddConnection}>
            <Button variant="primary" data-tour="add-host">
              <Icon name="serverPlus" />
              <span>{t("添加连接", "Add connection")}</span>
            </Button>
          </AddConnectionMenu>
        </Toolbar>
        {(total > 0 || search || scope !== "all") && (
          <Toolbar className="lib-filters">
            <SearchInput
              aria-label={t("筛选连接", "Filter connections")}
              placeholder={t("名称、地址、用户或命名空间…", "Name, address, user or namespace…")}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
            <SegmentedControl role="group" aria-label={t("连接筛选", "Connection filters")}>
              <Segment aria-pressed={scope === "all"} onClick={() => setScope("all")}>
                {activeWorkspace
                  ? t("本项目全部 ({count})", "In project ({count})", { count: total })
                  : t("全部 ({count})", "All ({count})", { count: total })}
              </Segment>
              {(clusters.length > 0 || scope === "clusters" || scope === "ssh") && (<>
                <Segment aria-pressed={scope === "ssh" || scope === "connected" || scope === "production"} onClick={() => setScope("ssh")}>
                  SSH ({hosts.length})
                </Segment>
                <Segment aria-pressed={scope === "clusters"} onClick={() => setScope("clusters")}>
                  Kubernetes ({clusters.length})
                </Segment>
              </>)}
            </SegmentedControl>
            <SegmentedControl role="group" aria-label={t("SSH 状态筛选","SSH status filters")}>
              <Segment aria-pressed={scope === "connected"} onClick={() => setScope(scope === "connected" ? "all" : "connected")}>
                {t("已连接 ({count})", "Connected ({count})", {
                  count: hosts.filter((h) => readySet.has(h.id)).length,
                })}
              </Segment>
              <Segment aria-pressed={scope === "production"} onClick={() => setScope(scope === "production" ? "all" : "production")}>
                {t("生产 ({count})", "Production ({count})", {
                  count: hosts.filter((h) => h.production).length,
                })}
              </Segment>
            </SegmentedControl>
          </Toolbar>
        )}
      </Toolbar>

      {!filtered.length && !clusterRows.length ? (
        <EmptyState
          icon={total ? "search" : "server"}
          title={
            total
              ? t("没有匹配的连接", "No matching connections")
              : activeWorkspace && allHosts.length > 0
                ? t("项目「{name}」暂无连接", "No connections linked to \"{name}\"", {
                    name: activeWorkspace.name,
                  })
                : t("开始使用 WingSH", "Get Started with WingSH")
          }
          action={
            total ? (
              <Button
                onClick={() => {
                  setSearch("");
                  setScope("all");
                }}
              >
                {t("清除筛选", "Clear filters")}
              </Button>
            ) : activeWorkspace && allHosts.length > 0 ? (
              <>
                <Button
                  variant="primary"
                  onClick={() => onOpenWorkspaces("edit", activeWorkspace.id)}
                >
                  {t("关联已有主机", "Link existing hosts")}
                </Button>
                <AddConnectionMenu onAdd={onAddConnection}>
                  <Button>
                    {t("添加连接", "Add connection")}
                  </Button>
                </AddConnectionMenu>
                <Button
                  onClick={() => setActiveWorkspaceId("")}
                >
                  {t("查看全部连接", "Show all connections")}
                </Button>
              </>
            ) : (
              <>
                <AddConnectionMenu onAdd={onAddConnection}>
                  <Button variant="primary">
                    {t("添加连接", "Add connection")}
                  </Button>
                </AddConnectionMenu>
                <Button
                  onClick={() => onOpenSettings("transfer")}
                >
                  {t("导入主机", "Import hosts")}
                </Button>
                <Button onClick={openAISetup}>
                  {t("连接 AI 工具", "Connect AI tools")}
                </Button>
              </>
            )
          }
        >
          {total ? (
            t("换一个关键词或筛选范围。", "Try a different keyword or filter.")
          ) : activeWorkspace && allHosts.length > 0 ? (
            t(
              "可以关联已有主机，或添加 SSH 服务器和 Kubernetes 集群。",
              "Link existing hosts or add an SSH server or Kubernetes cluster.",
            )
          ) : (
            t(
              "添加 SSH 服务器或 Kubernetes 集群，按项目设置 AI 操作权限。凭据保留在本机，输出按隐私设置保护。",
              "Add an SSH server or Kubernetes cluster and set AI permissions per project. Credentials stay on your device, and output follows your privacy settings.",
            )
          )}
        </EmptyState>
      ) : (
        <div className="lib-layout">
          <div className="lib-table" role="region" aria-label={t("连接列表", "Connection list")}>
            <div className="lib-row head" aria-hidden="true">
              <span>{t("连接", "Connection")}</span>
              <span>{t("连接状态", "Status")}</span>
              <span className="lib-col-jump">{t("链路", "Route")}</span>
              <span>{t("AI 策略", "AI Policy")}</span>
              <span style={{ textAlign: "right" }}>{t("操作", "Actions")}</span>
            </div>
            {filtered.map((h) => {
              const conn = connectionForHost(connections, h.id);
              const state = conn?.state ?? "closed";
              const isSel = !clusterSelected && selected?.id === h.id;
              const rowBusy = isHostBusy(h.id, conn?.id);
              const rowTrust = trustHostSet.has(h.id);
              const rowMfa = mfaHostSet.has(h.id);
              const address = `${h.user}@${h.address}${h.port !== 22 ? `:${h.port}` : ""}`;
              const proxyRoute = h.proxy_version ? (h.proxy_trusted ? "ProxyCommand" : t("代理待确认", "Review proxy")) : undefined;
              const jump = h.jump_host_id ? hostMap.get(h.jump_host_id)?.name ?? t("跳板机不可用", "Jump host unavailable") : undefined;
              return (
                <div
                  key={h.id}
                  className={`lib-row ${isSel ? "selected" : ""}`}
                  onClick={() => selectHost(h.id)}
                  onDoubleClick={() => focusOrOpenHost(h, false)}
                >
                  <ButtonBase
                    className="lib-cell-main lib-row-select"
                    aria-pressed={isSel}
                    title={t("单击选中，双击打开会话", "Click to select, double-click to open session")}
                    onClick={() => selectHost(h.id)}
                    onDoubleClick={(e) => {
                      e.stopPropagation();
                      focusOrOpenHost(h, false);
                    }}
                  >
                    <Icon name="server" className="lg lib-host-icon" />
                    <span className="lib-host-title">
                      <span className="lib-cell-name" title={h.name}>{h.name}</span>
                      {h.production && <span className="lib-production">{t("生产", "Prod")}</span>}
                    </span>
                    <span className="lib-host-meta">
                      <span className="mono lib-address" title={address}>{address}</span>
                      <span className="lib-inline-route">{authMethodLabel(h.auth_method)}</span>
                    </span>
                    {proxyRoute && <span className="lib-inline-route">{proxyRoute}</span>}
                    {jump && <span className="lib-inline-route">{t("经 {jump}", "Via {jump}", { jump })}</span>}
                  </ButtonBase>
                  <div>
                    <ConnectionStateLabel state={state} />
                  </div>
                  <div className="lib-col-jump" title={proxyRoute ?? jump}>
                    {proxyRoute ?? jump ?? t("直连", "Direct")}
                    <div className="lib-auth">{authMethodLabel(h.auth_method)}</div>
                  </div>
                  <div data-tour={isSel ? "host-policy" : undefined} className="lib-policy" data-policy={h.policy}>
                    {h.policy === "auto" && <Icon name="connect" className="sm" />}
                    {h.policy === "deny" && <Icon name="lock" className="sm" />}
                    {hostPolicyLabel(h, locale)}
                  </div>
                  <div
                    className="lib-actions"
                    onClick={(e) => e.stopPropagation()}
                    onDoubleClick={(e) => e.stopPropagation()}
                  >
                    {state === "ready" ? (
                      <Button
                        size="sm"
                        onClick={() => focusOrOpenHost(h, false)}
                      >
                        <Icon name="terminal" />
                        {t("终端", "Terminal")}
                      </Button>
                    ) : state === "connecting" ? (
                      <Button
                        size="sm"
                        disabled={rowBusy}
                        onClick={() =>
                          conn &&
                          void closeConnection(conn.id)
                        }
                      >
                        {t("取消", "Cancel")}
                      </Button>
                    ) : state === "awaiting_user_action" && rowTrust ? (
                      <Button
                        variant="primary" size="sm"
                        onClick={() => openTrustForHost(h.id)}
                      >
                        {t("核对指纹", "Verify Key")}
                      </Button>
                    ) : state === "awaiting_user_action" && rowMfa ? (
                      <Button
                        variant="primary" size="sm"
                        onClick={() => openMfaForHost(h.id)}
                      >
                        {t("完成 MFA", "Complete MFA")}
                      </Button>
                    ) : (
                      <Button
                        size="sm"
                        disabled={rowBusy}
                        onClick={() => void connectHost(h, { autoOpenTerminal: true })}
                      >
                        <Icon name="connect" className="sm" />
                        {state === "awaiting_user_action"
                          ? t("输凭据", "Credentials")
                          : t("连接", "Connect")}
                      </Button>
                    )}
                    <ActionMenu label={t("{name} 更多操作", "More actions for {name}", { name: h.name })} items={[
                      { label: t("AI 任务", "AI Tasks"), icon: "clock", onSelect: () => openHostTasks(h.id) },
                      { label: t("文件管理 (SFTP)", "Files (SFTP)"), icon: "folder", onSelect: () => openHostFiles(h.id) },
                      { label: t("服务器状态", "Server Status"), icon: "activity", onSelect: () => focusSession(h.id) },
                      { label: t("连接与授权", "Connection & Access"), icon: "shield", onSelect: () => onOpenHostInspector(h) },
                      { label: t("配置主机", "Edit Host"), icon: "edit", onSelect: () => onEditHost(h) },
                    ]} />
                  </div>
                </div>
              );
            })}
            {clusterRows.map((b) => {
              const duplicate = clusters.some(other => other.id !== b.id && other.context === b.context);
              const info = [projects.get(b.workspace_id), b.namespaces?.join(", "), duplicate && b.id.slice(-6)].filter(Boolean).join(" · ");
              return (
                <div key={b.id} className={clusterSelected?.id===b.id?"lib-row selected":"lib-row"} onClick={() => setSelectedClusterId(b.id)} onDoubleClick={()=>openCluster(b.id)}>
                  <ButtonBase className="lib-cell-main lib-row-select" aria-pressed={clusterSelected?.id===b.id} title={t("单击选中，双击打开集群","Click to select, double-click to open cluster")}>
                    <Icon name="cluster" className="lg lib-host-icon" />
                    <span className="lib-host-title">
                      <span className="lib-cell-name" title={b.context}>{b.context}</span>
                    </span>
                    <span className="lib-host-meta">
                      <span className="lib-address" title={info}>{info}</span>
                    </span>
                    <span className="lib-inline-route">Kubernetes</span>
                  </ButtonBase>
                  <span>{t("按需连接", "On demand")}</span>
                  <span className="lib-col-jump">Kubernetes</span>
                  <div className="lib-policy">
                    <div>{t("查询", "Read")} · {labels[b.read_policy]}</div>
                    <div>{t("日志", "Logs")} · {labels[b.log_policy]}</div>
                    <div>{t("扩缩容","Scale")} {b.scale_enabled?t("开","On"):t("关","Off")} · {t("终端","Shell")} {b.terminal_enabled?t("开","On"):t("关","Off")}</div>
                  </div>
                  <div className="lib-actions" onClick={e=>e.stopPropagation()} onDoubleClick={e=>e.stopPropagation()}>
                    <Button size="sm" onClick={()=>openCluster(b.id)}>{t("打开集群", "Open cluster")}</Button>
                    <KubeConnection binding={b}/>
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}
