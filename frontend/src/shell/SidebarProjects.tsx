import { AddConnectionMenu } from "../features/hosts/AddConnectionMenu";
import * as ContextMenu from "@radix-ui/react-context-menu";
import { useNavigationStore } from "../app/state/tabsStore";
import { SidebarBranch } from "./SidebarBranch";
import { Icon } from "../shared/ui/Icon";
import { useI18n } from "../shared/i18n";
import { SidebarHostRow } from "./SidebarHostRow";
import { shortenPath } from "./sidebarTypes";
import type { SidebarTreeModel } from "./useSidebarTree";

export function SidebarProjects({ model }: { model: SidebarTreeModel }) {
  const { t } = useI18n();
  const {
    projectEntries,
    activeWorkspaceId,
    q,
    expandedWs,
    toggleProjectExpanded,
    toggleProjectScope,
    onAddConnection,
    onOpenWorkspaces,
    ungroupedHosts,
    ungroupedOpen,
    setUngroupedOpen,
    allHosts,
    workspaces,
  } = model;
  const openCluster = useNavigationStore(s=>s.openCluster);
  const selectedCluster = useNavigationStore(s=>s.mainView==="cluster"?s.clusterId:"");
  const showUngrouped = ungroupedOpen || Boolean(q);
  return (
    <>
      {projectEntries.map(({ workspace: ws, hosts: wsHosts, clusters, pendingCount }) => {
        const isSelected = activeWorkspaceId === ws.id;
        const isExpanded = Boolean(q) || expandedWs.has(ws.id);
        return (
          <div
            key={ws.id}
            className={`sb-proj-group ${isExpanded ? "" : "folded"}`}
          >
            <ContextMenu.Root>
              <ContextMenu.Trigger asChild>
                <div className="sb-proj-wrap">
                  <button type="button" className="tb-icon sb-proj-expand" aria-expanded={isExpanded}
                    aria-label={isExpanded ? t("收起项目 {name}", "Collapse project {name}", { name: ws.name }) : t("展开项目 {name}", "Expand project {name}", { name: ws.name })}
                    onClick={() => toggleProjectExpanded(ws)}>
                    <Icon name="chevronDown" className="sm chev" />
                  </button>
                  <button
                    type="button"
                    className={`sb-proj-row ${isSelected ? "active" : ""}`}
                    aria-expanded={isExpanded}
                    title={
                      ws.local_path
                        ? t("{name} · 自动识别目录 {path}", "{name} · Auto-detect folder {path}", {
                            name: ws.name,
                            path: shortenPath(ws.local_path),
                          })
                        : ws.name
                    }
                    onClick={() => toggleProjectExpanded(ws)}
                  >
                    <Icon name={isExpanded ? "folderOpen" : "folder"} className="sb-folder" />
                    <span className="sb-proj-name">{ws.name}</span>
                    {isSelected && (
                      <span
                        className="sb-proj-active-dot"
                        aria-hidden="true"
                        title={t("当前项目筛选", "Active workspace filter")}
                      />
                    )}
                    <span className="sb-proj-count num" title={t("{n} 个连接", "{n} connections", { n: wsHosts.length+clusters.length })}>
                      {wsHosts.length+clusters.length}<span className="sb-proj-unit">{t(" 个", " connections")}</span>
                    </span>
                    {pendingCount > 0 && (
                      <span
                        className="srow-pending num"
                        title={t("{n} 个待审批", "{n} pending approvals", { n: pendingCount })}
                      >
                        <Icon name="approval" className="sm" />
                        {pendingCount}
                      </span>
                    )}
                  </button>
                  <span className="sb-proj-actions">
                    <AddConnectionMenu onAdd={(kind) => onAddConnection(ws.id, kind)}>
                      <button
                        type="button"
                        className="tb-icon"
                        aria-label={t("添加连接到 {name}", "Add connection to {name}", { name: ws.name })}
                        title={t("添加连接到「{name}」", "Add connection to \"{name}\"", { name: ws.name })}
                     >
                        <Icon name="plus" />
                      </button>
                    </AddConnectionMenu>
                    <button
                      type="button"
                      className="tb-icon"
                      aria-label={t("编辑项目 {name}", "Edit workspace {name}", { name: ws.name })}
                      title={t("编辑项目「{name}」", "Edit workspace \"{name}\"", { name: ws.name })}
                      onClick={(e) => {
                        e.stopPropagation();
                        onOpenWorkspaces("edit", ws.id);
                      }}
                    >
                      <Icon name="edit" className="sm" />
                    </button>
                  </span>
                </div>
              </ContextMenu.Trigger>
              <ContextMenu.Portal>
                <ContextMenu.Content
                  className="popover-menu radix-popover-surface"
                  aria-label={t("{name} 项目菜单", "{name} workspace menu", { name: ws.name })}
                >
                  <ContextMenu.Label className="popover-head">
                    {t("项目 · {name}", "Workspace · {name}", { name: ws.name })}
                  </ContextMenu.Label>
                  <ContextMenu.Item
                    className="popover-item"
                    onSelect={() => toggleProjectScope(ws)}
                  >
                    <span>
                      {isSelected
                        ? t("显示全部主机（取消筛选）", "Show all hosts (clear filter)")
                        : t("仅筛选查看此项目", "Filter by this workspace")}
                    </span>
                  </ContextMenu.Item>
                  <ContextMenu.Item
                    className="popover-item"
                    onSelect={() => onAddConnection(ws.id, "ssh")}
                  >
                    <span>{t("添加 SSH 服务器…", "Add SSH server…")}</span>
                  </ContextMenu.Item>
                  <ContextMenu.Item className="popover-item" onSelect={() => onAddConnection(ws.id, "kube")}>
                    <span>{t("添加 Kubernetes 集群…", "Add Kubernetes cluster…")}</span>
                  </ContextMenu.Item>
                  <ContextMenu.Item
                    className="popover-item"
                    onSelect={() => onOpenWorkspaces("edit", ws.id)}
                  >
                    <span>{t("编辑项目路径与主机…", "Edit workspace folder & hosts…")}</span>
                  </ContextMenu.Item>
                </ContextMenu.Content>
              </ContextMenu.Portal>
            </ContextMenu.Root>

            <SidebarBranch open={isExpanded}>
              <div className="sb-proj-children">
                {wsHosts.map((h) => <SidebarHostRow key={`ws:${ws.id}:${h.id}`} scopeKey={`ws:${ws.id}`} h={h} model={model} />)}
                {clusters.map(b=><button key={b.id} type="button" className="sb-cluster"
                  aria-current={selectedCluster===b.id?"page":undefined}
                  title={["Kubernetes",b.context,b.id,b.namespaces?.join(", ")].join(" · ")}
                  onClick={()=>openCluster(b.id)}>
                  <Icon name="cluster"/><span>{b.context}</span>
                  <small>{clusters.some(other=>other.id!==b.id && other.context===b.context)?b.id.slice(-6):"K8s"}</small>
                </button>)}
                {!clusters.length && wsHosts.length === 0 && (
                  <div className="sb-proj-empty">
                    <span>{t("暂无连接", "No connections")}</span>
                    <button
                      type="button"
                      className="link-btn"
                      style={{ fontSize: "11.5px" }}
                      onClick={() => onOpenWorkspaces("edit", ws.id)}
                    >
                      {t("关联", "Assign")}
                    </button>
                  </div>
                )}
              </div>
            </SidebarBranch>
          </div>
        );
      })}

      {ungroupedHosts.length > 0 && (
        <>
          {projectEntries.length > 0 && <div className="sb-proj-divider" />}
          <div
            className={`sb-section ${!showUngrouped ? "folded" : ""}`}
          >
            {projectEntries.length > 0 && (
              <button
                type="button"
                className="sb-sec-head"
                aria-expanded={showUngrouped}
                onClick={() => setUngroupedOpen((v) => !v)}
              >
                <Icon name="chevronDown" className="sm chev" />
                <Icon name={showUngrouped ? "folderOpen" : "folder"} className="sb-folder" />
                <span className="sb-sec-title">{t("未归属主机", "Ungrouped hosts")}</span>
                <span className="sb-sec-count num">{ungroupedHosts.length}</span>
              </button>
            )}
            <SidebarBranch open={showUngrouped}>
              <div className="sb-sec-body">
                {ungroupedHosts.map((h) => <SidebarHostRow key={`ungrouped:${h.id}`} scopeKey="ungrouped" h={h} model={model} />)}
              </div>
            </SidebarBranch>
          </div>
        </>
      )}

      {projectEntries.length === 0 && ungroupedHosts.length === 0 && (
        <div className="sb-empty">
          {allHosts.length || workspaces.length ? (
            t("没有匹配的项目或连接", "No matching workspaces or connections")
          ) : (
            <div className="sb-empty-actions">
              <span>{t("还没有连接或项目", "No connections or projects yet")}</span>
              <div className="sb-empty-btns">
                <AddConnectionMenu onAdd={(kind) => onAddConnection("", kind)}>
                  <button
                    type="button"
                    className="btn sm"
                 >
                    <Icon name="serverPlus" className="sm" />
                    <span>{t("添加连接", "Add connection")}</span>
                  </button>
                </AddConnectionMenu>
                <button
                  type="button"
                  className="btn sm"
                  onClick={() => onOpenWorkspaces("new")}
                >
                  <Icon name="folderPlus" className="sm" />
                  <span>{t("新建项目", "New project")}</span>
                </button>
              </div>
            </div>
          )}
        </div>
      )}
    </>
  );
}
