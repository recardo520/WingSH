import { AddConnectionMenu } from "../features/hosts/AddConnectionMenu";
import { Icon } from "../shared/ui/Icon";
import appIconUrl from "../shared/assets/wingsh-icon.svg";
import { isMac } from "../api";
import { useI18n } from "../shared/i18n";
import { useNavigationStore } from "../app/state/tabsStore";

import { useSidebarTree } from "./useSidebarTree";
import { SidebarAttention } from "./SidebarAttention";
import { SidebarActivity } from "./SidebarActivity";
import { SidebarProjects } from "./SidebarProjects";
import { type SidebarTreeProps } from "./sidebarTypes";
export type { SidebarTreeProps } from "./sidebarTypes";
export function SidebarTree(props: SidebarTreeProps) {
  const { t } = useI18n();
  const openLibrary = useNavigationStore((s) => s.openLibrary);
  const model = useSidebarTree(props);
  const {
    open,
    onToggleOpen,
    searchRef,
    onOpenWorkspaces,
    onStartResize,
    resizing,
    activeWorkspaceId,
    setActiveWorkspaceId,
    activeWorkspace,
    workspaces,
    viewMode,
    setViewMode,
    filterOpen,
    setFilterOpen,
    query,
    setQuery,
    priorityItems,
    attentionBadgeTone,
  } = model;
  return (
    <aside
      className={`sidebar ${open ? "" : "collapsed"}`}
      aria-label={t("项目与主机导航", "Workspaces and hosts")}
    >
      <div className="sb-top">
        <button
          type="button"
          className="sb-brand"
          title={t("返回连接库", "Go to Connection Library")}
          onClick={openLibrary}
        >
          <img className="sb-brand-icon" src={appIconUrl} width={20} height={20} alt="" aria-hidden="true" />
          <span>WingSH</span>
        </button>
        <div className="sb-top-actions">
          <AddConnectionMenu onAdd={(kind) => props.onAddConnection(activeWorkspaceId??"", kind)}>
            <button
              type="button"
              className="tb-icon"
              aria-label={t("添加连接", "Add connection")}
              title={t("添加连接", "Add connection")}
           >
              <Icon name="serverPlus" />
            </button>
          </AddConnectionMenu>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("收起侧栏", "Collapse sidebar")}
            title={t("收起侧栏 ({key})", "Collapse sidebar ({key})", { key: isMac ? "⌘B" : "Ctrl+Shift+B" })}
            onClick={onToggleOpen}
          >
            <Icon name="panel" />
          </button>
        </div>
      </div>

      {/* Sidebar Mode Switcher: Projects / Attention / Activity */}
      <div className="sb-proj-head">
        <div className="sb-view-tabs" role="tablist" aria-label={t("侧栏视图切换", "Sidebar views")}>
          <button
            type="button"
            role="tab"
            aria-selected={viewMode === "projects"}
            className={`sb-view-tab ${viewMode === "projects" ? "active" : ""}`}
            onClick={() => setViewMode("projects")}
          >
            {t("项目", "Projects")}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={viewMode === "attention"}
            className={`sb-view-tab ${viewMode === "attention" ? "active" : ""}`}
            onClick={() => setViewMode("attention")}
          >
            <span>{t("待办", "Inbox")}</span>
            {priorityItems.length > 0 && (
              <span className={`sb-tab-badge num ${attentionBadgeTone}`}>
                {priorityItems.length}
              </span>
            )}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={viewMode === "activity"}
            className={`sb-view-tab ${viewMode === "activity" ? "active" : ""}`}
            onClick={() => setViewMode("activity")}
          >
            {t("动态", "Activity")}
          </button>
        </div>
      </div>

      <div className="sb-project-scope" data-tour="projects">
        <label className="sr-only" htmlFor="sb-scope-select">
          {t("视图", "View")}
        </label>
        <select
          id="sb-scope-select"
          className="sb-scope-select"
          aria-label={t("浏览项目筛选", "Browsing project filter")}
          title={t("仅切换界面浏览范围；AI 访问权限仍由会话项目与主机策略决定", "Changes UI browsing scope only; AI access follows session project and host policy")}
          value={activeWorkspaceId}
          onChange={(e) => setActiveWorkspaceId(e.target.value)}
        >
          <option value="">{t("全部项目", "All projects")}</option>
          {workspaces.map((ws) => (
            <option key={ws.id} value={ws.id}>
              {ws.name}
            </option>
          ))}
          {activeWorkspaceId && !activeWorkspace && (
            <option value={activeWorkspaceId}>{t("项目已删除", "Deleted project")}</option>
          )}
        </select>
        {activeWorkspaceId && (
          <button
            type="button"
            className="link-btn"
            onClick={() => setActiveWorkspaceId("")}
          >
            {t("全部", "All")}
          </button>
        )}
        <div className="sb-proj-tools">
          <button
            type="button"
            className={`tb-icon ${filterOpen || query ? "active" : ""}`}
            aria-label={t("筛选项目与主机", "Filter workspaces and hosts")}
            title={t("筛选项目、主机、待办或动态 (/)", "Filter hosts, inbox, or activity (/)")}
            onClick={() => {
              if (filterOpen && !query) {
                setFilterOpen(false);
              } else {
                setFilterOpen(true);
                requestAnimationFrame(() => searchRef.current?.focus());
              }
            }}
          >
            <Icon name="filter" />
          </button>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("新建项目", "New workspace")}
            title={t("新建项目分组", "New workspace")}
            onClick={() => onOpenWorkspaces("new")}
          >
            <Icon name="folderPlus" />
          </button>
        </div>
      </div>

      {(filterOpen || query) && (
        <div className="sb-filter" style={{ paddingTop: "4px" }}>
          <div className="sb-filter-box">
            <Icon name="search" className="sm" />
            <input
              ref={searchRef}
              aria-label={t("筛选项目与主机", "Filter workspaces and hosts")}
              placeholder={
                viewMode === "attention"
                  ? t("筛选待办事项…", "Filter inbox…")
                  : viewMode === "activity"
                    ? t("筛选动态或任务…", "Filter activity or jobs…")
                    : t("筛选项目或连接…", "Filter projects or connections…")
              }
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                  if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) { if (e.key === "Escape") e.preventDefault(); e.stopPropagation(); return; }
                if (e.key === "Escape") {
                  e.stopPropagation();
                  if (query) setQuery("");
                  else setFilterOpen(false);
                }
              }}
            />
            <button
              type="button"
              className="sb-filter-clear"
              aria-label={t("关闭筛选", "Close filter")}
              onClick={() => {
                setQuery("");
                setFilterOpen(false);
              }}
            >
              <Icon name="close" className="sm" />
            </button>
          </div>
        </div>
      )}

      <nav
        className="sb-list"
        aria-label={
          viewMode === "attention"
            ? t("待办事项", "Inbox items")
            : viewMode === "activity"
              ? t("最近动态", "Recent activity")
              : t("项目与主机列表", "Workspaces and hosts")
        }
      >
        {viewMode === "attention" ? (
          <SidebarAttention model={model} />
        ) : viewMode === "activity" ? (
          <SidebarActivity model={model} />
        ) : (
          <SidebarProjects model={model} />
        )}
      </nav>

      {open && (
        <div
          className={`sb-resizer ${resizing ? "active" : ""}`}
          role="separator"
          aria-orientation="vertical"
          aria-label={t("调整侧栏宽度", "Resize sidebar")}
          onMouseDown={onStartResize}
        />
      )}
    </aside>
  );
}
