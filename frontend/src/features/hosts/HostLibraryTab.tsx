import { useMemo, useState } from "react";
import {
  authMethodLabel,
  desktopCall,
  connectionForHost,
  labels,
  type Host,
} from "../../api";
import { ActionMenu } from "../../shared/ui/ActionMenu";
import { ConnectionStateLabel } from "./ConnectionStateLabel";
import { EmptyState } from "../../shared/ui/EmptyState";
import { Icon } from "../../shared/ui/Icon";
import { useI18n } from "../../shared/i18n";
import type { SettingsTab } from "../settings/SettingsSheet";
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
  onAddHost,
  onEditHost,
  onOpenHostInspector,
  onOpenWorkspaces,
  onOpenSettings,
}: {
  visible: boolean;
  onAddHost: () => void;
  onAddViaJump?: (jump: Host) => void;
  onEditHost: (host: Host) => void;
  onOpenHostInspector: (host: Host) => void;
  onOpenWorkspaces: (mode: "new" | "edit", workspaceId?: string) => void;
  onOpenSettings: (tab?: SettingsTab) => void;
}) {
  const { t } = useI18n();
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const activeWorkspace = useActiveWorkspace();
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  const setActiveWorkspaceId = usePreferencesStore((s) => s.setActiveWorkspaceId);
  const { action, connectHost, openTrustForHost, openMfaForHost } =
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
  const openHostTools = useSessionsStore((s) => s.openHostTools);
  const { focusOrOpenHost } = useSessionActions();

  const [search, setSearch] = useState("");
  const [scope, setScope] = useState<"all" | "connected" | "production">("all");

  const allHosts = snapshot?.hosts ?? [];
  const hosts = useMemo(() => {
    if (!activeWorkspace) return activeWorkspaceId ? [] : allHosts;
    const set = new Set(activeWorkspace.host_ids);
    return allHosts.filter((h) => set.has(h.id));
  }, [allHosts, activeWorkspace, activeWorkspaceId]);
  const connections = snapshot?.connections ?? [];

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
    const q = search.trim().toLocaleLowerCase();
    return hosts.filter((h) => {
      if (scope === "connected" && !readySet.has(h.id)) return false;
      if (scope === "production" && !h.production) return false;
      if (!q) return true;
      return `${h.name} ${h.user}@${h.address}:${h.port}`.toLocaleLowerCase().includes(q);
    });
  }, [hosts, scope, readySet, search]);

  const selected = useMemo(
    () => filtered.find((h) => h.id === selectedHostForLibrary) ?? filtered[0],
    [filtered, selectedHostForLibrary],
  );

  return (
    <div className="page-wrap" hidden={!visible} aria-label={t("主机库", "Host Library")}>
      <div className="page-head">
        <div className="page-tools">
          <h1 className="page-title">{t("主机库", "Host Library")}</h1>
          <div className="sb-filter-box" style={{ width: "220px" }}>
            <Icon name="search" className="sm" />
            <input
              aria-label={t("筛选主机", "Filter hosts")}
              placeholder={t("筛选名称、地址或用户…", "Filter by name, address, or user…")}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
          <div className="seg" role="group" aria-label={t("主机筛选", "Host filters")}>
            <button type="button" className={scope === "all" ? "active" : ""} onClick={() => setScope("all")}>
              {t("全部 ({count})", "All ({count})", { count: hosts.length })}
            </button>
            <button type="button" className={scope === "connected" ? "active" : ""} onClick={() => setScope("connected")}>
              {t("已连接 ({count})", "Connected ({count})", {
                count: hosts.filter((h) => readySet.has(h.id)).length,
              })}
            </button>
            <button type="button" className={scope === "production" ? "active" : ""} onClick={() => setScope("production")}>
              {t("生产 ({count})", "Production ({count})", {
                count: hosts.filter((h) => h.production).length,
              })}
            </button>
          </div>
        </div>
        <div className="page-tools">
          {activeWorkspace && (
            <div style={{ display: "inline-flex", alignItems: "center", gap: "6px", marginRight: "4px" }}>
              <span className="muted" style={{ fontSize: "12px" }}>
                {t("仅显示项目：{name}", "Workspace: {name}", { name: activeWorkspace.name })}
              </span>
              <button
                type="button"
                className="link-btn subtle"
                style={{ fontSize: "11.5px" }}
                onClick={() => onOpenWorkspaces("edit", activeWorkspace.id)}
              >
                {t("编辑", "Edit")}
              </button>
              <button
                type="button"
                className="link-btn"
                style={{ fontSize: "11.5px" }}
                onClick={() => setActiveWorkspaceId("")}
              >
                {t("查看全部主机", "Show all hosts")}
              </button>
            </div>
          )}
          <button type="button" className="btn sm" data-tour="host-transfer" onClick={() => onOpenSettings("ssh-import")}>
            {t("导入 / 导出", "Import / Export")}
          </button>
          <button type="button" className="btn sm primary" data-tour="add-host" onClick={onAddHost}>
            <Icon name="serverPlus" className="sm" />
            <span>{t("添加主机", "Add Host")}</span>
          </button>
        </div>
      </div>

      {!filtered.length ? (
        <EmptyState
          icon="server"
          title={
            hosts.length
              ? t("没有匹配的主机", "No matching hosts")
              : activeWorkspace && allHosts.length > 0
                ? t("项目「{name}」暂未关联主机", "No hosts linked to \"{name}\"", {
                    name: activeWorkspace.name,
                  })
                : t("开始使用 WingSH", "Get Started with WingSH")
          }
          action={
            hosts.length ? (
              <button
                type="button"
                className="btn"
                onClick={() => {
                  setSearch("");
                  setScope("all");
                }}
              >
                {t("清除筛选", "Clear filters")}
              </button>
            ) : activeWorkspace && allHosts.length > 0 ? (
              <>
                <button
                  type="button"
                  className="btn primary"
                  onClick={() => onOpenWorkspaces("edit", activeWorkspace.id)}
                >
                  {t("关联已有主机", "Link existing hosts")}
                </button>
                <button type="button" className="btn" onClick={onAddHost}>
                  {t("添加主机", "Add Host")}
                </button>
                <button
                  type="button"
                  className="btn"
                  onClick={() => setActiveWorkspaceId("")}
                >
                  {t("查看全部主机", "Show all hosts")}
                </button>
              </>
            ) : (
              <>
                <button type="button" className="btn primary" onClick={onAddHost}>
                  {t("添加主机", "Add Host")}
                </button>
                <button
                  type="button"
                  className="btn"
                  onClick={() => onOpenSettings("ssh-import")}
                >
                  {t("导入主机", "Import hosts")}
                </button>
                <button type="button" className="btn" onClick={openAISetup}>
                  {t("连接 AI 工具", "Connect AI tools")}
                </button>
              </>
            )
          }
        >
          {hosts.length ? (
            t("换一个关键词或筛选范围。", "Try a different keyword or filter.")
          ) : activeWorkspace && allHosts.length > 0 ? (
            t(
              "该项目尚未关联主机，可以关联已有主机或直接新增一台。",
              "This project has no hosts yet. Link existing hosts or add a new one.",
            )
          ) : (
            t(
              "添加服务器，让 AI 按主机权限自动执行或提交审批。凭据保留在本机，输出按隐私设置保护。",
              "Add a server and let AI run tasks automatically or request approval according to host permissions. Credentials stay on your device, and output follows your privacy settings.",
            )
          )}
        </EmptyState>
      ) : (
        <div className="lib-layout">
          <div className="lib-table" role="region" aria-label={t("主机列表", "Host list")}>
            <div className="lib-row head" aria-hidden="true">
              <span>{t("主机", "Host")}</span>
              <span>{t("连接状态", "Status")}</span>
              <span className="lib-col-jump">{t("链路", "Route")}</span>
              <span>{t("AI 策略", "AI Policy")}</span>
              <span style={{ textAlign: "right" }}>{t("操作", "Actions")}</span>
            </div>
            {filtered.map((h) => {
              const conn = connectionForHost(connections, h.id);
              const state = conn?.state ?? "closed";
              const isSel = selected?.id === h.id;
              const rowBusy = isHostBusy(h.id, conn?.id);
              const rowTrust = trustHostSet.has(h.id);
              const rowMfa = mfaHostSet.has(h.id);
              const jump = h.jump_host_id ? hostMap.get(h.jump_host_id) : undefined;
              return (
                <div
                  key={h.id}
                  className={`lib-row ${isSel ? "selected" : ""}`}
                  onClick={() => setSelectedHostForLibrary(h.id)}
                  onDoubleClick={() => focusOrOpenHost(h, false)}
                >
                  <button
                    type="button"
                    className="lib-cell-main lib-row-select"
                    aria-pressed={isSel}
                    title={t("单击选中，双击打开会话", "Click to select, double-click to open session")}
                    onClick={() => setSelectedHostForLibrary(h.id)}
                    onDoubleClick={(e) => {
                      e.stopPropagation();
                      focusOrOpenHost(h, false);
                    }}
                  >
                    <span className={`sdot ${state}`} />
                    <span style={{ minWidth: 0, textAlign: "left" }}>
                      <span style={{ display: "flex", alignItems: "center", gap: "6px" }}>
                        <span className="lib-cell-name">{h.name}</span>
                        {h.production && (
                          <span style={{ fontSize: "11px", color: "var(--danger)", flex: "none" }}>
                            {t("生产", "Prod")}
                          </span>
                        )}
                      </span>
                      <span className="mono" style={{ display: "block", fontSize: "11px", color: "var(--ink-3)" }}>
                        {h.user}@{h.address}
                        {h.port !== 22 ? `:${h.port}` : ""} · {authMethodLabel(h.auth_method)}
                      </span>
                    </span>
                  </button>
                  <div>
                    <ConnectionStateLabel state={state} />
                  </div>
                  <div className="lib-col-jump" style={{ fontSize: "12px", color: "var(--ink-3)", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                    {jump ? jump.name : t("直连", "Direct")}
                  </div>
                  <div data-tour={isSel ? "host-policy" : undefined} style={{ fontSize: "12px", color: "var(--ink-2)" }}>
                    {labels[h.policy]}
                  </div>
                  <div
                    style={{ display: "flex", justifyContent: "flex-end", gap: "6px" }}
                    onClick={(e) => e.stopPropagation()}
                    onDoubleClick={(e) => e.stopPropagation()}
                  >
                    {state === "ready" ? (
                      <button
                        type="button"
                        className="btn sm"
                        onClick={() => focusOrOpenHost(h, false)}
                      >
                        {t("终端", "Terminal")}
                      </button>
                    ) : state === "connecting" ? (
                      <button
                        type="button"
                        className="btn sm"
                        disabled={rowBusy}
                        onClick={() =>
                          conn &&
                          void action(`conn:${conn.id}`, () =>
                            desktopCall("CloseConnection", conn.id),
                          )
                        }
                      >
                        {t("取消", "Cancel")}
                      </button>
                    ) : state === "awaiting_user_action" && rowTrust ? (
                      <button
                        type="button"
                        className="btn sm primary"
                        onClick={() => openTrustForHost(h.id)}
                      >
                        {t("核对指纹", "Verify Key")}
                      </button>
                    ) : state === "awaiting_user_action" && rowMfa ? (
                      <button
                        type="button"
                        className="btn sm primary"
                        onClick={() => openMfaForHost(h.id)}
                      >
                        {t("完成 MFA", "Complete MFA")}
                      </button>
                    ) : (
                      <button
                        type="button"
                        className="btn sm"
                        disabled={rowBusy}
                        onClick={() => void connectHost(h, { autoOpenTerminal: true })}
                      >
                        {state === "awaiting_user_action"
                          ? t("输凭据", "Credentials")
                          : t("连接", "Connect")}
                      </button>
                    )}
                    <ActionMenu label={t("{name} 更多操作", "More actions for {name}", { name: h.name })} items={[
                      { label: t("AI 任务", "AI Tasks"), onSelect: () => openHostTasks(h.id) },
                      { label: t("文件管理 (SFTP)", "Files (SFTP)"), onSelect: () => openHostFiles(h.id) },
                      { label: t("服务器状态", "Server Status"), onSelect: () => openHostTools(h.id) },
                      { label: t("连接与授权", "Connection & Access"), onSelect: () => onOpenHostInspector(h) },
                      { label: t("配置主机", "Edit Host"), onSelect: () => onEditHost(h) },
                    ]} />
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
