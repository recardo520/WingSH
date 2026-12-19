import { Button, ButtonBase } from "../shared/ui/Controls";
import { useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import {
  isMac,
  terminalControlStatus,
} from "../api";
import { GrantStatus } from "../features/approvals";
import { PrivacyStatus } from "../features/privacy";
import { useI18n } from "../shared/i18n";
import {
  DEFAULT_TERM_FONT_SIZE,
  MAX_TERM_FONT_SIZE,
  MIN_TERM_FONT_SIZE,
  formatTerminalLabel,
  useCoreDataStore,
  usePreferencesStore,
  useTerminalNamesStore,
  useTerminalRuntimeStore,
} from "../app/state/coreStore";
import {
  useActiveHost,
  useActiveSession,
  useActiveTerminal,
  useNavigationStore,
  useSessionActions,
  useSessionsStore,
} from "../app/state/tabsStore";

export function StatusFooter() {
  const { t } = useI18n();
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const terminals = useCoreDataStore((s) => s.terminals);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const loaded = useCoreDataStore((s) => s.loaded);
  const coreOnline = useCoreDataStore((s) => s.coreOnline);
  const terminalMeta = useTerminalRuntimeStore((s) => s.terminalMeta);
  const termFontSize = usePreferencesStore((s) => s.termFontSize);
  const adjustTermFontSize = usePreferencesStore((s) => s.adjustTermFontSize);
  const terminalNames = useTerminalNamesStore((s) => s.names);
  const getTerminalLabel = (t: (typeof terminals)[number]) =>
    formatTerminalLabel(t, terminalNames[t.id]);
  const mainView = useNavigationStore((s) => s.mainView);
  const toggleDock = useNavigationStore((s) => s.toggleDock);
  const activeSession = useActiveSession();
  const activeTerminal = useActiveTerminal();
  const activeHost = useActiveHost();
  const focusTerminal = useSessionsStore((s) => s.focusTerminal);
  const { focusOrOpenHost } = useSessionActions();

  const [openPop, setOpenPop] = useState<
    "conns" | "terms" | "grants" | "font" | "privacy" | null
  >(null);

  const readyConnections = (snapshot?.connections ?? []).filter(
    (c) => c.state === "ready",
  );
  const activeTerminals = terminals.filter(
    (t) => t.state === "ready" || t.state === "opening",
  );

  const jumpHost = activeHost?.jump_host_id
    ? hostMap.get(activeHost.jump_host_id)
    : undefined;

  const activeTermDims = activeTerminal
    ? terminalMeta[activeTerminal.id]
    : undefined;

  const handlePopEscape = (e: KeyboardEvent) => {
    if (e.isComposing || e.keyCode === 229) {
      e.preventDefault();
      return;
    }
    e.stopPropagation();
  };

  return (
    <footer className="status-footer" aria-label={t("状态栏", "Status bar")}>
      <div className="sf-group left">
        {!coreOnline && loaded ? (
          <span className="sf-static danger">{t("核心离线", "Core offline")}</span>
        ) : activeHost && mainView === "session" && activeSession ? (
          <ButtonBase
            className="sf-btn mono sf-endpoint"
            title={t("点击展开主机与会话检查器 ({key})", "Toggle host & session inspector ({key})", { key: isMac ? "⌘I" : "Ctrl+Shift+I" })}
            onClick={() => toggleDock("inspector")}
          >
            {activeHost.user}@{activeHost.address}:{activeHost.port}
            {activeHost?.proxy_version ? " · ProxyCommand" : jumpHost ? t(" · 经由 {name}", " · via {name}", { name: jumpHost.name }) : ""}
          </ButtonBase>
        ) : (
          <span className="sf-static">
            {coreOnline ? "WingSH" : t("正在连接核心…", "Connecting to core…")}
          </span>
        )}
        <span className="sf-sep" />
        <Popover.Root
          open={openPop === "conns"}
          onOpenChange={(open) => setOpenPop(open ? "conns" : null)}
        >
          <Popover.Trigger asChild>
            <ButtonBase
              className="sf-btn num"
              title={t("查看活跃 SSH 连接", "View active SSH connections")}
            >
              {t("{n} SSH 连接", "{n} SSH conn", { n: readyConnections.length })}
            </ButtonBase>
          </Popover.Trigger>
          <Popover.Portal>
            <Popover.Content
              side="top"
              align="start"
              sideOffset={6}
              collisionPadding={8}
              className="popover-menu radix-popover-surface"
              style={{
                maxHeight: "min(520px, calc(100vh - 80px))",
                overflowY: "auto",
              }}
              role="menu"
              aria-label={t("活跃 SSH 连接", "Active SSH connections")}
              onEscapeKeyDown={handlePopEscape}
            >
              <div className="popover-head">
                {t("活跃 SSH 连接（{n}）", "Active SSH connections ({n})", { n: readyConnections.length })}
              </div>
              {readyConnections.length ? (
                readyConnections.map((c) => {
                  const h = hostMap.get(c.host_id);
                  const hostConns = readyConnections.filter(
                    (x) => x.host_id === c.host_id,
                  );
                  const connIdx =
                    hostConns.length > 1
                      ? hostConns.findIndex((x) => x.id === c.id) + 1
                      : 0;
                  const termCount = activeTerminals.filter(
                    (term) => term.connection_id === c.id,
                  ).length;
                  const metaParts: string[] = [];
                  if (connIdx > 0) metaParts.push(t("连接 #{n}", "Conn #{n}", { n: connIdx }));
                  metaParts.push(
                    termCount > 0
                      ? t("{n} 个终端", "{n} terminals", { n: termCount })
                      : t("已就绪", "Ready"),
                  );
                  return (
                    <ButtonBase
                      key={c.id}
                      className="popover-item"
                      onClick={() => {
                        setOpenPop(null);
                        if (h) focusOrOpenHost(h, false);
                      }}
                    >
                      <span>{h?.name ?? c.host_id}</span>
                      <span
                        className="num"
                        style={{ fontSize: "var(--text-small)", color: "var(--ink-3)" }}
                      >
                        {metaParts.join(" · ")}
                      </span>
                    </ButtonBase>
                  );
                })
              ) : (
                <div className="popover-head" style={{ fontWeight: "var(--weight-regular)" }}>
                  {t("暂无已建立连接", "No active connections")}
                </div>
              )}
            </Popover.Content>
          </Popover.Portal>
        </Popover.Root>

        <Popover.Root
          open={openPop === "terms"}
          onOpenChange={(open) => setOpenPop(open ? "terms" : null)}
        >
          <Popover.Trigger asChild>
            <ButtonBase
              className="sf-btn num"
              title={t("快速跳转到活跃交互终端", "Jump to an active terminal")}
            >
              {t("{n} SSH 终端", "{n} SSH term", { n: activeTerminals.length })}
            </ButtonBase>
          </Popover.Trigger>
          <Popover.Portal>
            <Popover.Content
              side="top"
              align="start"
              sideOffset={6}
              collisionPadding={8}
              className="popover-menu radix-popover-surface"
              style={{
                maxHeight: "min(520px, calc(100vh - 80px))",
                overflowY: "auto",
              }}
              role="menu"
              aria-label={t("活跃交互终端", "Active terminals")}
              onEscapeKeyDown={handlePopEscape}
            >
              <div className="popover-head">
                {t("活跃交互终端（{n}）", "Active terminals ({n})", { n: activeTerminals.length })}
              </div>
              {activeTerminals.length ? (
                activeTerminals.map((term) => {
                  const h = hostMap.get(term.host_id);
                  const status = terminalControlStatus(term, h?.policy);
                  return (
                    <ButtonBase
                      key={term.id}
                      className="popover-item"
                      title={status.description}
                      onClick={() => {
                        setOpenPop(null);
                        focusTerminal(term.id);
                      }}
                    >
                      <span>
                        {h?.name ?? term.host_id} · {getTerminalLabel(term)}
                      </span>
                      <span
                        style={{
                          fontSize: "var(--text-small)",
                          color:
                            status.tone === "warn"
                              ? "var(--warn)"
                              : status.tone === "live"
                                ? "var(--accent)"
                                : "var(--ink-3)",
                        }}
                      >
                        {status.label}
                      </span>
                    </ButtonBase>
                  );
                })
              ) : (
                <div className="popover-head" style={{ fontWeight: "var(--weight-regular)" }}>
                  {t("暂无活跃终端", "No active terminals")}
                </div>
              )}
            </Popover.Content>
          </Popover.Portal>
        </Popover.Root>

        {snapshot?.sleep_held && (
          <>
            <span className="sf-sep" />
            <span
              className="sf-static"
              title={t("有活跃任务或终端正在运行，已请求阻止空闲睡眠", "Preventing idle sleep while jobs or terminals are active")}
            >
              {t("防休眠中", "Awake")}
            </span>
          </>
        )}
      </div>

      <div className="sf-group right">
        <GrantStatus
          open={openPop === "grants"}
          onOpenChange={(open) => setOpenPop(open ? "grants" : null)}
          onEscapeKeyDown={handlePopEscape}
        />

        {activeTerminal && (
          <>
            {activeTermDims && (
              <span className="sf-static mono num" title={t("当前终端列数与行数", "Current terminal columns and rows")}>
                {activeTermDims.cols}×{activeTermDims.rows}
              </span>
            )}
            <Popover.Root
              open={openPop === "font"}
              onOpenChange={(open) => setOpenPop(open ? "font" : null)}
            >
              <Popover.Trigger asChild>
                <ButtonBase
                  className={`sf-btn mono num ${openPop === "font" ? "active" : ""}`}
                  aria-label={t("调整终端字号（当前 {size}px）", "Adjust terminal font size (currently {size}px)", { size: termFontSize })}
                  title={t("点击调整终端字号", "Adjust terminal font size")}
                >
                  {termFontSize}px
                </ButtonBase>
              </Popover.Trigger>
              <Popover.Portal>
                <Popover.Content
                  side="top"
                  align="end"
                  sideOffset={6}
                  collisionPadding={8}
                  className="popover-menu radix-popover-surface sf-font-pop"
                  role="dialog"
                  aria-label={t("终端字号", "Terminal font size")}
                  onEscapeKeyDown={handlePopEscape}
                >
                  <div className="popover-head">{t("终端字号", "Terminal font size")}</div>
                  <div className="sf-font-controls">
                    <Button
                      size="sm"
                      aria-label={t("缩小终端字号", "Decrease font size")}
                      disabled={termFontSize <= MIN_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(termFontSize - 1)}
                    >
                      A-
                    </Button>
                    <span className="mono num sf-font-val">{termFontSize}px</span>
                    <Button
                      size="sm"
                      aria-label={t("增大终端字号", "Increase font size")}
                      disabled={termFontSize >= MAX_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(termFontSize + 1)}
                    >
                      A+
                    </Button>
                    <Button
                      size="sm" variant="plain"
                      disabled={termFontSize === DEFAULT_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(DEFAULT_TERM_FONT_SIZE)}
                    >
                      {t("重置", "Reset")}
                    </Button>
                  </div>
                </Popover.Content>
              </Popover.Portal>
            </Popover.Root>
            <span className="sf-sep" />
          </>
        )}

        <PrivacyStatus
          open={openPop === "privacy"}
          onOpenChange={(open) => setOpenPop(open ? "privacy" : null)}
          onEscapeKeyDown={handlePopEscape}
        />
      </div>
    </footer>
  );
}
