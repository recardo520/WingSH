import { adaptPrivacyDashboard } from "../api/adapters";
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import {
  desktopCall,
  errorText,
  isMac,
  terminalControlStatus,
  type PrivacyDashboard,
} from "../api";
import { formatCount } from "../features/privacy/privacyLabels";
import { formatDateLocale, useI18n, message } from "../shared/i18n";
import {
  DEFAULT_TERM_FONT_SIZE,
  MAX_TERM_FONT_SIZE,
  MIN_TERM_FONT_SIZE,
  formatTerminalLabel,
  useAirlockStore,
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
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

const GrantCountdown = memo(function GrantCountdown({
  expiresAt,
}: {
  expiresAt: string;
}) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [expiresAt]);
  const sec = Math.max(0, Math.ceil((Date.parse(expiresAt) - now) / 1000));
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return (
    <span className="mono num">
      {String(m).padStart(2, "0")}:{String(s).padStart(2, "0")}
    </span>
  );
});

export function StatusFooter() {
  const { t, locale } = useI18n();
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const terminals = useCoreDataStore((s) => s.terminals);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const loaded = useCoreDataStore((s) => s.loaded);
  const coreOnline = useCoreDataStore((s) => s.coreOnline);
  const { action } = useCoreActions();
  const busyKeys = useFeedbackStore((s) => s.busyKeys);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const terminalMeta = useTerminalRuntimeStore((s) => s.terminalMeta);
  const termFontSize = usePreferencesStore((s) => s.termFontSize);
  const adjustTermFontSize = usePreferencesStore((s) => s.adjustTermFontSize);
  const advanceAirlockCursor = useAirlockStore((s) => s.advanceAirlockCursor);
  const terminalNames = useTerminalNamesStore((s) => s.names);
  const isBusy = (key: string) => busyKeys.has(key);
  const getTerminalLabel = (t: (typeof terminals)[number]) =>
    formatTerminalLabel(t, terminalNames[t.id]);
  const mainView = useNavigationStore((s) => s.mainView);
  const toggleDock = useNavigationStore((s) => s.toggleDock);
  const openPrivacy = useNavigationStore((s) => s.openPrivacy);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const activeSession = useActiveSession();
  const activeTerminal = useActiveTerminal();
  const activeHost = useActiveHost();
  const focusTerminal = useSessionsStore((s) => s.focusTerminal);
  const { focusOrOpenHost } = useSessionActions();

  const [openPop, setOpenPop] = useState<
    "conns" | "terms" | "grants" | "font" | "privacy" | null
  >(null);
  const [privacyDash, setPrivacyDash] = useState<PrivacyDashboard | null>(null);
  const [privacyLoading, setPrivacyLoading] = useState(false);
  const [privacyErr, setPrivacyErr] = useState("");
  const privacyReqRef = useRef(0);
  const privacyAcceptedRef = useRef({ processId: "", generation: 0 });

  const readyConnections = (snapshot?.connections ?? []).filter(
    (c) => c.state === "ready",
  );
  const activeTerminals = terminals.filter(
    (t) => t.state === "ready" || t.state === "opening",
  );
  const grants = useMemo(
    () =>
      [...(snapshot?.approval_grants ?? [])].sort(
        (a, b) => Date.parse(a.expires_at) - Date.parse(b.expires_at),
      ),
    [snapshot?.approval_grants],
  );

  // Close grants popover cleanly when all grants expire or are revoked.
  useEffect(() => {
    if (openPop === "grants" && grants.length === 0) {
      setOpenPop(null);
    }
  }, [openPop, grants.length]);

  const jumpHost = activeHost?.jump_host_id
    ? hostMap.get(activeHost.jump_host_id)
    : undefined;

  const activeTermDims = activeTerminal
    ? terminalMeta[activeTerminal.id]
    : undefined;

  const privacySummary = snapshot?.privacy;
  const privacyEnabled = Boolean(privacySummary && privacySummary.mode !== "off");
  const sessionHits = privacySummary?.session_hits ?? 0;
  const modelUnavailable = privacySummary?.mode === "rules+model" &&
    ["error", "not_installed", "unsupported"].includes(privacyDash?.model_state ?? "");
  const privacyLabel = !privacyEnabled
    ? t("隐私：关", "Privacy: Off")
    : sessionHits > 0
      ? t("隐私：已开启 · 已替换 {hits}", "Privacy: On · {hits} masked", {
          hits: formatCount(sessionHits),
        })
      : t("隐私：已开启", "Privacy: On");

  const loadPrivacyPopover = useCallback(async () => {
    const seq = ++privacyReqRef.current;
    setPrivacyLoading(true);
    setPrivacyErr("");
    try {
      const res = adaptPrivacyDashboard(await desktopCall("PrivacyStats", "session"));
      if (seq !== privacyReqRef.current) return;
      const cur = privacyAcceptedRef.current;
      if (
        cur.processId === res.process_id &&
        res.stats_generation < cur.generation
      ) {
        return;
      }
      privacyAcceptedRef.current = {
        processId: res.process_id,
        generation: res.stats_generation,
      };
      setPrivacyDash(res);
      if (res.process_id && res.live_latest_seq > 0) {
        advanceAirlockCursor(
          res.process_id,
          res.stats_generation,
          res.live_latest_seq,
        );
      }
    } catch (e) {
      if (seq === privacyReqRef.current) setPrivacyErr(errorText(e));
    } finally {
      if (seq === privacyReqRef.current) setPrivacyLoading(false);
    }
  }, [advanceAirlockCursor]);

  useEffect(() => {
    if (openPop !== "privacy") return;
    void loadPrivacyPopover();
  }, [
    openPop,
    privacySummary?.event_seq,
    privacySummary?.stats_generation,
    privacySummary?.process_id,
    privacySummary?.revision,
    loadPrivacyPopover,
  ]);

  const handlePopEscape = (e: KeyboardEvent) => {
    if (e.isComposing || e.keyCode === 229) {
      e.preventDefault();
      return;
    }
    e.stopPropagation();
  };

  const singleGrant = grants.length === 1 ? grants[0] : undefined;
  const singleGrantHost = singleGrant ? hostMap.get(singleGrant.host_id) : undefined;
  const singleGrantRevoking = singleGrant ? isBusy(`grant:${singleGrant.host_id}`) : false;

  const grantsPopoverBody = (
    <Popover.Portal>
      <Popover.Content
        side="top"
        align="end"
        sideOffset={6}
        collisionPadding={8}
        className="popover-menu radix-popover-surface"
        style={{
          minWidth: "288px",
          maxWidth: "360px",
          maxHeight: "min(520px, calc(100vh - 80px))",
          overflowY: "auto",
        }}
        role="menu"
        aria-label={t("临时免确认授权列表", "Temporary approval grants")}
        onEscapeKeyDown={handlePopEscape}
      >
        <div
          className="popover-head"
          style={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            gap: "10px",
          }}
        >
          <span>{t("临时免确认授权（{n} 台主机）", "Temporary grants ({n} hosts)", { n: grants.length })}</span>
          {grants.length > 1 && (
            <button
              type="button"
              className="link-btn danger"
              style={{ fontSize: "11px" }}
              disabled={isBusy("grant:all")}
              onClick={() =>
                void action("grant:all", async () => {
                  for (const g of grants) {
                    await desktopCall("RevokeApprovalGrant", g.host_id);
                  }
                  pushToast(
                    message("已撤销全部 {n} 台主机临时免确认", "Revoked temporary grants for all {n} hosts", {
                      n: grants.length,
                    }),
                    "warn",
                  );
                })
              }
            >
              {isBusy("grant:all") ? t("撤销中…", "Revoking…") : t("全部撤销", "Revoke all")}
            </button>
          )}
        </div>
        <div style={{ maxHeight: "260px", overflowY: "auto" }}>
          {grants.map((g) => {
            const h = hostMap.get(g.host_id);
            const revoking =
              isBusy(`grant:${g.host_id}`) || isBusy("grant:all");
            return (
              <div
                key={g.id}
                style={{
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  gap: "8px",
                  padding: "5px 8px",
                  borderRadius: "5px",
                }}
              >
                <button
                  type="button"
                  className="link-btn subtle"
                  style={{
                    minWidth: 0,
                    flex: 1,
                    justifyContent: "flex-start",
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                    whiteSpace: "nowrap",
                    color: "var(--ink)",
                  }}
                  title={t("截止 {time}，点击查看主机任务", "Until {time}; click to view host jobs", {
                    time: new Date(g.expires_at).toLocaleTimeString(formatDateLocale(locale)),
                  })}
                  onClick={() => {
                    setOpenPop(null);
                    openHostTasks(g.host_id);
                  }}
                >
                  {h?.name ?? g.host_id}
                </button>
                <span style={{ color: "var(--warn)", fontSize: "11.5px", flex: "none" }}>
                  <GrantCountdown expiresAt={g.expires_at} />
                </span>
                <button
                  type="button"
                  className="btn sm danger"
                  style={{ minHeight: "22px", padding: "0 7px", fontSize: "11px" }}
                  disabled={revoking}
                  onClick={() =>
                    void action(`grant:${g.host_id}`, async () => {
                      await desktopCall("RevokeApprovalGrant", g.host_id);
                      pushToast(
                        message("已撤销「{host}」临时免确认", "Revoked temporary grant for \"{host}\"", {
                          host: h?.name ?? g.host_id,
                        }),
                        "warn",
                      );
                    })
                  }
                >
                  {revoking ? t("撤销中…", "Revoking…") : t("撤销", "Revoke")}
                </button>
              </div>
            );
          })}
        </div>
      </Popover.Content>
    </Popover.Portal>
  );

  return (
    <footer className="status-footer" aria-label={t("状态栏", "Status bar")}>
      <div className="sf-group left">
        {!coreOnline && loaded ? (
          <span className="sf-static danger">{t("核心离线", "Core offline")}</span>
        ) : activeHost && mainView === "session" && activeSession ? (
          <button
            type="button"
            className="sf-btn mono sf-endpoint"
            title={t("点击展开主机与会话检查器 ({key})", "Toggle host & session inspector ({key})", { key: isMac ? "⌘I" : "Ctrl+Shift+I" })}
            onClick={() => toggleDock("inspector")}
          >
            {activeHost.user}@{activeHost.address}:{activeHost.port}
            {activeHost?.proxy_version ? " · ProxyCommand" : jumpHost ? t(" · 经由 {name}", " · via {name}", { name: jumpHost.name }) : ""}
          </button>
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
            <button
              type="button"
              className="sf-btn num"
              title={t("查看活跃 SSH 连接", "View active SSH connections")}
            >
              {t("{n} SSH 连接", "{n} SSH conn", { n: readyConnections.length })}
            </button>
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
                    <button
                      key={c.id}
                      type="button"
                      className="popover-item"
                      onClick={() => {
                        setOpenPop(null);
                        if (h) focusOrOpenHost(h, false);
                      }}
                    >
                      <span>{h?.name ?? c.host_id}</span>
                      <span
                        className="num"
                        style={{ fontSize: "11px", color: "var(--ink-3)" }}
                      >
                        {metaParts.join(" · ")}
                      </span>
                    </button>
                  );
                })
              ) : (
                <div className="popover-head" style={{ fontWeight: 400 }}>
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
            <button
              type="button"
              className="sf-btn num"
              title={t("快速跳转到活跃交互终端", "Jump to an active terminal")}
            >
              {t("{n} SSH 终端", "{n} SSH term", { n: activeTerminals.length })}
            </button>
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
                    <button
                      key={term.id}
                      type="button"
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
                          fontSize: "11px",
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
                    </button>
                  );
                })
              ) : (
                <div className="popover-head" style={{ fontWeight: 400 }}>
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
        {singleGrant ? (
          <span className="sf-grant-chip" role="status">
            <Popover.Root
              open={openPop === "grants"}
              onOpenChange={(open) => setOpenPop(open ? "grants" : null)}
            >
              <Popover.Trigger asChild>
                <button
                  type="button"
                  className="sf-btn warn"
                  aria-label={t("临时免确认：{host}", "Temporary grant: {host}", {
                    host: singleGrantHost?.name ?? singleGrant.host_id,
                  })}
                  title={t("临时免确认生效至 {time}，点击展开授权详情", "Temporary grant active until {time}; click for details", {
                    time: new Date(singleGrant.expires_at).toLocaleTimeString(formatDateLocale(locale)),
                  })}
                >
                  <span>{t("免确认", "Auto-grant")}</span>
                  <span className="sf-grant-host">
                    {singleGrantHost?.name ?? singleGrant.host_id}
                  </span>
                  <GrantCountdown expiresAt={singleGrant.expires_at} />
                </button>
              </Popover.Trigger>
              {grantsPopoverBody}
            </Popover.Root>
            <button
              type="button"
              className="link-btn danger"
              style={{ fontSize: "11px" }}
              disabled={singleGrantRevoking}
              onClick={() =>
                void action(`grant:${singleGrant.host_id}`, async () => {
                  await desktopCall("RevokeApprovalGrant", singleGrant.host_id);
                  pushToast(
                    message("已撤销「{host}」临时免确认", "Revoked temporary grant for \"{host}\"", {
                      host: singleGrantHost?.name ?? singleGrant.host_id,
                    }),
                    "warn",
                  );
                })
              }
            >
              {singleGrantRevoking ? t("撤销中…", "Revoking…") : t("撤销", "Revoke")}
            </button>
            <span className="sf-sep" />
          </span>
        ) : grants.length > 1 ? (
          <span className="sf-grant-chip" role="status">
            <Popover.Root
              open={openPop === "grants"}
              onOpenChange={(open) => setOpenPop(open ? "grants" : null)}
            >
              <Popover.Trigger asChild>
                <button
                  type="button"
                  className="sf-btn warn"
                  aria-label={t("临时免确认（{n} 台主机）", "Temporary grants ({n} hosts)", { n: grants.length })}
                  title={t("点击查看全部临时免确认授权并撤销", "View or revoke all temporary approval grants")}
                >
                  <span>{t("免确认 · {n} 台", "Grants · {n}", { n: grants.length })}</span>
                  <GrantCountdown expiresAt={grants[0].expires_at} />
                  <span aria-hidden="true">▾</span>
                </button>
              </Popover.Trigger>
              {grantsPopoverBody}
            </Popover.Root>
            <span className="sf-sep" />
          </span>
        ) : null}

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
                <button
                  type="button"
                  className={`sf-btn mono num ${openPop === "font" ? "active" : ""}`}
                  aria-label={t("调整终端字号（当前 {size}px）", "Adjust terminal font size (currently {size}px)", { size: termFontSize })}
                  title={t("点击调整终端字号", "Adjust terminal font size")}
                >
                  {termFontSize}px
                </button>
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
                    <button
                      type="button"
                      className="btn sm"
                      aria-label={t("缩小终端字号", "Decrease font size")}
                      disabled={termFontSize <= MIN_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(termFontSize - 1)}
                    >
                      A-
                    </button>
                    <span className="mono num sf-font-val">{termFontSize}px</span>
                    <button
                      type="button"
                      className="btn sm"
                      aria-label={t("增大终端字号", "Increase font size")}
                      disabled={termFontSize >= MAX_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(termFontSize + 1)}
                    >
                      A+
                    </button>
                    <button
                      type="button"
                      className="btn sm ghost"
                      disabled={termFontSize === DEFAULT_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(DEFAULT_TERM_FONT_SIZE)}
                    >
                      {t("重置", "Reset")}
                    </button>
                  </div>
                </Popover.Content>
              </Popover.Portal>
            </Popover.Root>
            <span className="sf-sep" />
          </>
        )}

        <Popover.Root
          open={openPop === "privacy"}
          onOpenChange={(open) => setOpenPop(open ? "privacy" : null)}
        >
          <Popover.Trigger asChild>
            <button
              type="button"
              className={`sf-btn num ${openPop === "privacy" ? "active" : ""}`}
              aria-label={t("隐私防护速览", "Privacy overview")}
              title={t("查看隐私防护速览或进入防护看板", "View privacy shield summary or open cockpit")}
            >
              {privacyEnabled && (
                <span
                  className="pv-dot"
                  style={{ background: "var(--live)" }}
                  aria-hidden="true"
                />
              )}
              <span>{privacyLabel}</span>
            </button>
          </Popover.Trigger>
          <Popover.Portal>
            <Popover.Content
              side="top"
              align="end"
              sideOffset={6}
              collisionPadding={8}
              className="popover-menu radix-popover-surface"
              style={{
                minWidth: "332px",
                maxWidth: "360px",
                padding: 0,
                maxHeight: "min(520px, calc(100vh - 80px))",
                overflowY: "auto",
              }}
              role="dialog"
              aria-label={t("隐私防护速览", "Privacy overview")}
              onEscapeKeyDown={handlePopEscape}
            >
              <div className="pv-pop-card">
                <div className="pv-pop-head">
                  <div>
                    <div className="pv-pop-title">
                      <span
                        className="pv-dot"
                        style={{
                          background: modelUnavailable
                            ? "var(--warn)"
                            : privacyEnabled
                            ? "var(--pv-emerald)"
                            : "var(--ink-4)",
                        }}
                      />
                      <span>
                        {modelUnavailable
                          ? t("隐私防护需要处理", "Privacy protection needs attention")
                          : privacyEnabled
                          ? t("隐私防护已开启", "Privacy protection on")
                          : t("隐私脱敏未开启", "Privacy redaction off")}
                      </span>
                    </div>
                  </div>
                  <span className="pv-badge mono">{t("本次会话", "Session")}</span>
                </div>

                {modelUnavailable && (
                  <div className="msg-warn" role="alert" style={{ margin: 0 }}>
                    {t("本地模型暂不可用，AI 输出读取受阻", "Local model unavailable; AI output reading is blocked")}
                  </div>
                )}

                {privacyDash?.health.incomplete && (
                  <div className="msg-warn" role="alert" style={{ margin: 0, fontSize: "11px" }}>
                    {t("历史统计写入受限：{reason}", "History stats write limited: {reason}", {
                      reason: privacyDash.health.error || t("部分历史计数暂未写入磁盘", "Some historical counts were not persisted to disk"),
                    })}
                  </div>
                )}

                {privacyErr && (
                  <div className="msg-error" role="alert" style={{ margin: 0, fontSize: "11.5px" }}>
                    {privacyErr}
                  </div>
                )}

                <div className="pv-pop-metrics">
                  <div style={{ display: "flex", alignItems: "baseline", gap: "6px" }}>
                    <span className="pv-pop-big num">
                      {formatCount(
                        privacyDash?.total_hits ?? privacySummary?.session_hits ?? 0,
                      )}
                    </span>
                    <span className="footnote">{t("次替换", "redactions")}</span>
                  </div>
                </div>

                {privacyLoading && !privacyDash && (
                  <p className="footnote" role="status">{t("读取中…", "Loading…")}</p>
                )}

                <div className="pv-pop-actions">
                  {(!privacyEnabled || modelUnavailable) && (
                    <button
                      type="button"
                      className="btn sm"
                      onClick={() => {
                        setOpenPop(null);
                        openPrivacy("rules");
                      }}
                    >
                      {t("防护设置", "Protection settings")}
                    </button>
                  )}
                  <button
                    type="button"
                    className="btn sm"
                    onClick={() => {
                      setOpenPop(null);
                      openPrivacy("mappings");
                    }}
                  >
                    {t("替换明细", "Mappings")}
                  </button>
                  {privacyErr && (
                    <button
                      type="button"
                      className="btn sm"
                      disabled={privacyLoading}
                      onClick={() => void loadPrivacyPopover()}
                    >
                      {t("重试", "Retry")}
                    </button>
                  )}
                </div>
              </div>
            </Popover.Content>
          </Popover.Portal>
        </Popover.Root>
      </div>
    </footer>
  );
}
