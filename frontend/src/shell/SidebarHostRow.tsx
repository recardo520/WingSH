import * as ContextMenu from "@radix-ui/react-context-menu";
import {
  desktopCall,
  connectionForHost,
  connectionLabel,
  terminalControlStatus,
  type Host,
} from "../api";
import { SidebarBranch } from "./SidebarBranch";
import { Icon } from "../shared/ui/Icon";
import { useI18n } from "../shared/i18n";

import type { SidebarTreeModel } from "./useSidebarTree";
export function SidebarHostRow({ model, scopeKey, h }: {
  model: Pick<SidebarTreeModel,
    "onAddViaJump"
    | "onEditHost"
    | "onOpenHostInspector"
    | "snapshot"
    | "openTrustForHost"
    | "openMfaForHost"
    | "action"
    | "getTerminalLabel"
    | "mainView"
    | "openHostTasks"
    | "activeTerminal"
    | "focusTerminal"
    | "openHostFiles"
    | "focusSession"
    | "openNewTerminal"
    | "focusOrOpenHost"
    | "collapsedHosts"
    | "toggleHostCollapsed"
    | "pendingByHost"
    | "terminalsByHost"
    | "activeHostId"
  >;
  scopeKey: string;
  h: Host;
}) {
  const { t } = useI18n();
  const {
    onAddViaJump,
    onEditHost,
    onOpenHostInspector,
    snapshot,
    openTrustForHost,
    openMfaForHost,
    action,
    getTerminalLabel,
    mainView,
    openHostTasks,
    activeTerminal,
    focusTerminal,
    openHostFiles,
    focusSession,
    openNewTerminal,
    focusOrOpenHost,
    collapsedHosts,
    toggleHostCollapsed,
    pendingByHost,
    terminalsByHost,
    activeHostId,
  } = model;
    const conn = connectionForHost(snapshot?.connections ?? [], h.id);
    const state = conn?.state ?? "closed";
    const pending = pendingByHost.get(h.id) ?? 0;
    const hostTerms = terminalsByHost.get(h.id) ?? [];
    const aiOwned = hostTerms.some(
      (t) => t.state === "ready" && t.input_owner === "ai",
    );
    const hasAiTerm = hostTerms.some(
      (t) => t.state === "ready" && (t.created_by_ai || t.read_allowed),
    );
    const isHostFolded = collapsedHosts.has(h.id);
    const hasActiveTerminalChild =
      mainView === "session" &&
      !isHostFolded &&
      hostTerms.some((t) => activeTerminal?.id === t.id);
    const isActiveHost = activeHostId === h.id && !hasActiveTerminalChild;
    const isActiveHostParent = activeHostId === h.id && hasActiveTerminalChild;
    const dotState = aiOwned ? "ai" : state;

    return (
      <div key={`${scopeKey}:${h.id}`}>
        <ContextMenu.Root>
          <ContextMenu.Trigger asChild>
            <div
              className={`srow-wrap ${isActiveHost ? "active" : ""} ${isActiveHostParent ? "parent-active" : ""} ${state !== "ready" && hostTerms.length === 0 ? "offline" : ""}`}
            >
              <button
                type="button"
                className="srow"
                title={`${h.name} · ${h.user}@${h.address}:${h.port} · ${connectionLabel(state)}${pending ? t(" · {n} 待审批", " · {n} pending", { n: pending }) : ""}`}
                onClick={() => {
                  if (state === "awaiting_user_action") {
                    const hasTrust = snapshot?.trust.some(
                      (t) => t.connection_id === conn?.id,
                    );
                    const hasMfa = snapshot?.authentication?.some(
                      (a) => a.connection_id === conn?.id,
                    );
                    if (hasTrust) {
                      openTrustForHost(h.id);
                      return;
                    }
                    if (hasMfa) {
                      openMfaForHost(h.id);
                      return;
                    }
                  }
                  focusOrOpenHost(h, false);
                }}
                onDoubleClick={() => focusOrOpenHost(h, false)}
              >
                <span className="srow-host-icon" aria-hidden="true">
                  <Icon name="server" />
                </span>
                <span className="srow-label">{h.name}</span>
                <span className="srow-meta">
                  {isHostFolded && (aiOwned ? (
                    <span className="srow-ai-tag warn" title={t("AI 正在输入", "AI controls input")}>
                      {t("AI输入", "AI input")}
                    </span>
                  ) : hasAiTerm ? (
                    <span className="srow-ai-tag" title={t("含 AI 终端", "Has AI terminal")}>
                      AI
                    </span>
                  ) : null)}
                  {pending > 0 && (
                    <span className="srow-pending num" title={t("{n} 个待审批", "{n} pending approvals", { n: pending })}>
                      {pending}
                    </span>
                  )}
                  {h.production && <span className="prod-dot" title={t("生产主机", "Production host")} />}
                </span>
              </button>
              <span className="srow-controls">
                <button
                  type="button"
                  className="srow-action"
                  aria-label={t("在 {name} 新建终端", "New terminal on {name}", { name: h.name })}
                  title={t("新建终端", "New terminal")}
                  onClick={() => {
                    if (isHostFolded) toggleHostCollapsed(h.id);
                    void openNewTerminal(h);
                  }}
                >
                  <Icon name="terminalPlus" className="sm" />
                </button>
                {hostTerms.length > 0 && (
                  <button
                    type="button"
                    className={`srow-fold ${isHostFolded ? "folded" : ""}`}
                    aria-label={
                      isHostFolded
                        ? t("展开 {name} 的终端列表", "Expand terminals for {name}", { name: h.name })
                        : t("收起 {name} 的终端列表", "Collapse terminals for {name}", { name: h.name })
                    }
                    aria-expanded={!isHostFolded}
                    title={
                      isHostFolded
                        ? t("展开 {n} 个终端", "Expand {n} terminal(s)", { n: hostTerms.length })
                        : t("收起 {n} 个终端", "Collapse {n} terminal(s)", { n: hostTerms.length })
                    }
                    onClick={() => {
                      toggleHostCollapsed(h.id);
                    }}
                  >
                    {isHostFolded && (
                      <span className="num" style={{ fontSize: "10.5px" }}>
                        {hostTerms.length}
                      </span>
                    )}
                    <Icon name="chevronDown" className="sm chev" />
                  </button>
                )}
              </span>
              <span
                className={`sdot ${dotState}`}
                title={aiOwned ? t("AI 正在输入", "AI controls input") : connectionLabel(state)}
              />
            </div>
          </ContextMenu.Trigger>
          <ContextMenu.Portal>
            <ContextMenu.Content
              className="popover-menu radix-popover-surface"
              aria-label={t("{name} 操作菜单", "{name} actions", { name: h.name })}
            >
              <ContextMenu.Label className="popover-head">{h.name}</ContextMenu.Label>
              <ContextMenu.Item
                className="popover-item"
                onSelect={() => {
                  void openNewTerminal(h);
                }}
              >
                <span>
                  {conn?.state === "ready"
                    ? t("新建交互终端", "New terminal")
                    : t("连接并打开终端", "Connect & open terminal")}
                </span>
              </ContextMenu.Item>
              <ContextMenu.Item
                className="popover-item"
                onSelect={() => {
                  openHostTasks(h.id);
                }}
              >
                <span>{t("查看 AI 任务", "View AI jobs")}</span>
              </ContextMenu.Item>
              <ContextMenu.Item
                className="popover-item"
                onSelect={() => {
                  openHostFiles(h.id);
                }}
              >
                <span>{t("打开文件管理 (SFTP)", "Open Files (SFTP)")}</span>
              </ContextMenu.Item>
              <ContextMenu.Item
                className="popover-item"
                onSelect={() => {
                  focusSession(h.id);
                }}
              >
                <span>{t("查看服务器状态", "Server status")}</span>
              </ContextMenu.Item>
              <ContextMenu.Separator className="popover-sep" />
              {!h.jump_host_id && !h.proxy_version && (
                <ContextMenu.Item
                  className="popover-item"
                  onSelect={() => {
                    onAddViaJump(h);
                  }}
                >
                  <span>{t("通过此主机添加目标…", "Add target via this host…")}</span>
                </ContextMenu.Item>
              )}
              <ContextMenu.Item
                className="popover-item"
                onSelect={() => {
                  onEditHost(h);
                }}
              >
                <span>{t("编辑主机配置…", "Edit host…")}</span>
              </ContextMenu.Item>
              <ContextMenu.Item
                className="popover-item"
                onSelect={() => {
                  onOpenHostInspector(h);
                }}
              >
                <span>{t("连接与授权…", "Connections & grants…")}</span>
              </ContextMenu.Item>
              {conn &&
                (conn.state === "ready" ||
                  conn.state === "connecting" ||
                  conn.state === "awaiting_user_action") && (
                  <>
                    <ContextMenu.Separator className="popover-sep" />
                    <ContextMenu.Item
                      className="popover-item danger"
                      onSelect={() => {
                        void action(`conn:${conn.id}`, () =>
                          desktopCall("CloseConnection", conn.id),
                        );
                      }}
                    >
                      <span>
                        {conn.state === "ready" ? t("断开连接", "Disconnect") : t("取消连接", "Cancel connection")}
                      </span>
                    </ContextMenu.Item>
                  </>
                )}
            </ContextMenu.Content>
          </ContextMenu.Portal>
        </ContextMenu.Root>

        {/* Nested open terminals (collapsible) right under each host */}
        {hostTerms.length > 0 && (
          <SidebarBranch open={!isHostFolded}>
            <div className="sb-host-terms">
              {hostTerms.map((term) => {
                const status = terminalControlStatus(term, h.policy);
                const isAiInput = status.tone === "warn";
                const isThisTermActive =
                  mainView === "session" && activeTerminal?.id === term.id;
                const label = getTerminalLabel(term);
                return (
                  <button
                    key={term.id}
                    type="button"
                    className={`srow-sub ${isThisTermActive ? "active" : ""} ${term.state === "closed" ? "offline" : ""}`}
                    title={`${h.name} · ${label} · ${status.description}`}
                    onClick={() => focusTerminal(term.id)}
                  >
                    <span
                      className={`srow-term-icon ${isAiInput ? "ai" : term.state}`}
                      aria-hidden="true"
                    >
                      <Icon name="terminal" className="sm" />
                    </span>
                    <span className="srow-label">{label}</span>
                    {term.state === "ready" && status.label !== t("人工", "Human") && (
                      <span className={`srow-ai-tag${isAiInput ? " warn" : ""}`}>
                        {isAiInput ? t("AI输入", "AI input") : status.label}
                      </span>
                    )}
                    {term.state === "closed" && (
                      <span className="srow-meta" style={{ fontSize: "10px" }}>
                        {t("已结束", "Ended")}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          </SidebarBranch>
        )}
      </div>
    );
}
