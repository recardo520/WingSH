import { memo, useEffect, useMemo, useRef, useState } from "react";
import {
  desktopCall,
  connectionForHost,
  connectionLabel,
  isMac,
  readyConnectionsForHost,
  type Host,
  type TerminalView,
} from "../api";
import { EmptyState } from "../shared/ui/EmptyState";
import { Icon } from "../shared/ui/Icon";
import { useI18n } from "../shared/i18n";
import { TerminalInputHandoff } from "../features/terminal/TerminalInputHandoff";
import { HostPulse } from "../features/inspect/HostPulse";
import {
  formatTerminalLabel,
  getTerminalHandle,
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
  useTerminalNamesStore,
} from "../app/state/coreStore";
import {
  useNavigationStore,
  useSessionActions,
  useSessionsStore,
  type HostSessionTab,
} from "../app/state/tabsStore";
import { TerminalTab } from "../features/terminal/TerminalTab";
import { SFTPBrowser } from "../features/sftp/SFTPBrowser";
import {
  countHostTransferBadges,
  useSFTPTransferStore,
} from "../features/sftp/sftpStore";

export const HostSessionView = memo(function HostSessionView({
  session,
  host,
  visible,
}: {
  session: HostSessionTab;
  host: Host;
  visible: boolean;
}) {
  const { t, isEn } = useI18n();
  const conn = useCoreDataStore((s) =>
    connectionForHost(s.snapshot?.connections ?? [], host.id),
  );
  const primaryReadyConnId = useCoreDataStore(
    (s) => readyConnectionsForHost(s.snapshot?.connections ?? [], host.id)[0]?.id ?? "",
  );
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const runningJobCount = useCoreDataStore((s) => {
    let count = 0;
    for (const j of s.snapshot?.jobs ?? []) {
      if (
        j.host_id === host.id &&
        (j.state === "running" ||
          j.state === "preparing" ||
          j.state === "queued")
      ) {
        count++;
      }
    }
    return count;
  });
  const hasTrust = useCoreDataStore((s) => {
    const c = connectionForHost(s.snapshot?.connections ?? [], host.id);
    return Boolean(c && s.snapshot?.trust.some((t) => t.connection_id === c.id));
  });
  const hasMfa = useCoreDataStore((s) => {
    const c = connectionForHost(s.snapshot?.connections ?? [], host.id);
    return Boolean(
      c && s.snapshot?.authentication?.some((a) => a.connection_id === c.id),
    );
  });
  const terminals = useCoreDataStore((s) => s.terminals);
  const terminalsComplete = useCoreDataStore((s) => s.terminalsComplete);
  const { action, connectHost, openTrustForHost, openMfaForHost } =
    useCoreActions();
  const connBusy = useFeedbackStore(
    (s) =>
      s.busyKeys.has(`host:${host.id}`) ||
      Boolean(conn && s.busyKeys.has(`conn:${conn.id}`)),
  );
  const terminalNames = useTerminalNamesStore((s) => s.names);
  const setTerminalName = useTerminalNamesStore((s) => s.setTerminalName);
  const getTerminalName = (terminalId: string) => terminalNames[terminalId] ?? "";
  const getTerminalLabel = (t: TerminalView) =>
    formatTerminalLabel(t, terminalNames[t.id]);
  const focusTerminal = useSessionsStore((s) => s.focusTerminal);
  const setSessionView = useSessionsStore((s) => s.setSessionView);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const confirmCloseSession = useSessionsStore(
    (s) => s.confirmCloseSessionHostId === host.id,
  );
  const setConfirmCloseSessionHostId = useSessionsStore(
    (s) => s.setConfirmCloseSessionHostId,
  );
  const closingSession = useSessionsStore(
    (s) => s.closingSessionHostId === host.id,
  );
  const closeFailure = useSessionsStore((s) =>
    s.sessionCloseFailure?.hostId === host.id ? s.sessionCloseFailure : null,
  );
  const clearSessionCloseFailure = useSessionsStore(
    (s) => s.clearSessionCloseFailure,
  );
  const { openNewTerminal, requestCloseTerminal, closeSessionTab } =
    useSessionActions();
  const getTerminalNumber = (terminalId: string) =>
    terminals.find((t) => t.id === terminalId)?.number ?? 0;

  const [editingTerminalId, setEditingTerminalId] = useState("");
  const [editingName, setEditingName] = useState("");
  const renameInputRef = useRef<HTMLInputElement>(null);
  const skipBlurCommitRef = useRef(false);

  const hostTerminals = useMemo(
    () => terminals.filter((t) => t.host_id === host.id),
    [terminals, host.id],
  );

  useEffect(() => {
    if (!editingTerminalId) return;
    const input = renameInputRef.current;
    if (input) {
      input.focus();
      input.select();
    }
  }, [editingTerminalId]);

  useEffect(() => {
    if (
      terminalsComplete &&
      editingTerminalId &&
      !hostTerminals.some((t) => t.id === editingTerminalId)
    ) {
      setEditingTerminalId("");
    }
  }, [editingTerminalId, hostTerminals, terminalsComplete]);

  const startRename = (t: TerminalView) => {
    skipBlurCommitRef.current = false;
    setEditingTerminalId(t.id);
    setEditingName(getTerminalName(t.id));
  };

  const commitRename = () => {
    if (!editingTerminalId) return;
    setTerminalName(editingTerminalId, editingName);
    setEditingTerminalId("");
  };

  const cancelRename = () => {
    skipBlurCommitRef.current = true;
    setEditingTerminalId("");
  };

  const activeTerm: TerminalView | undefined = useMemo(() => {
    if (!hostTerminals.length) return undefined;
    return (
      (session.activeTerminalId
        ? hostTermsFind(hostTerminals, session.activeTerminalId)
        : undefined) ??
      hostTerminals.find((t) => t.state === "ready" || t.state === "opening") ??
      hostTerminals[0]
    );
  }, [hostTerminals, session.activeTerminalId]);

  const isReady = Boolean(primaryReadyConnId);
  const connState = conn?.state ?? "closed";

  const hostWorkspaces = useMemo(
    () => (workspaces ?? []).filter((ws) => ws.host_ids.includes(host.id)),
    [workspaces, host.id],
  );

  const activeTermCount = hostTerminals.filter(
    (t) => t.state !== "closed" && t.state !== "closing",
  ).length;

  const isTerminalMode = session.view === "terminal";
  const isFilesMode = session.view === "files";
  const isOpsMode = session.view === "ops";

  const sftpActiveCount = useSFTPTransferStore(
    (s) => countHostTransferBadges(s, host.id).active,
  );
  const sftpConflictCount = useSFTPTransferStore(
    (s) => countHostTransferBadges(s, host.id).conflicts,
  );

  return (
    <section
      className="host-session-wrap"
      aria-label={t("{name} 会话工作区", "{name} session workspace", { name: host.name })}
      hidden={!visible}
    >
      {/* Slim 34px Host Session Strip: scrollable terminals + pinned Files/Status + compact controls */}
      <div className="session-strip">
        <div
          className="session-subtabs"
          role="tablist"
          aria-label={t("{name} 会话视图", "{name} session views", { name: host.name })}
          onKeyDown={(e) => {
            if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
            const target = e.target as HTMLElement | null;
            if (target?.tagName === "INPUT") return;
            const tabs = Array.from(
              e.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]'),
            );
            const cur = tabs.indexOf(target?.closest('[role="tab"]') as HTMLElement);
            if (cur < 0 || tabs.length < 2) return;
            e.preventDefault();
            const next =
              e.key === "ArrowRight"
                ? (cur + 1) % tabs.length
                : (cur - 1 + tabs.length) % tabs.length;
            tabs[next]?.focus();
            tabs[next]?.click();
          }}
        >
          <div className="session-term-tabs">
          {hostTerminals.map((term) => {
            const num = getTerminalNumber(term.id);
            const selected = isTerminalMode && activeTerm?.id === term.id;
            const isAiInput = term.state === "ready" && term.input_owner === "ai";
            const isHumanAssisting =
              term.state === "ready" && term.control_mode === "human_assisting";
            const isLocked =
              term.state === "ready" &&
              term.control_mode === "human" &&
              term.ai_access === "locked";
            const isConfirmOpen =
              term.state === "ready" &&
              term.control_mode === "human" &&
              host.policy === "confirm" &&
              term.ai_access === "open";
            const isClosed = term.state === "closed" || term.state === "closing";
            const dotState = isAiInput ? "ai" : term.state;
            const defaultLabel = term.created_by_ai
              ? t("AI 终端 #{num}", "AI Terminal #{num}", { num })
              : t("终端 #{num}", "Terminal #{num}", { num });
            const label = getTerminalLabel(term);
            const isEditing = editingTerminalId === term.id;

            return (
              <div
                key={term.id}
                role="tab"
                tabIndex={selected ? 0 : -1}
                aria-selected={selected}
                className={`stab ${selected ? "active" : ""} ${isAiInput ? "ai-active" : ""} ${isClosed ? "closed" : ""}`}
                title={`${label} · ${term.state === "ready" ? (isAiInput ? t("AI 正在协作操作", "AI collaborating") : isHumanAssisting ? t("人工协助中（点击「让 AI 继续」交还）", "Human assisting (click \"Resume AI\" to hand back)") : isLocked ? t("已禁止 AI 接入（不可读屏与接管）", "AI blocked (cannot read screen or take over)") : isConfirmOpen ? t("已开放给 AI 直接接管", "Open for direct AI takeover") : host.policy === "auto" ? t("人工控制（AI 可直接接管）", "Human controlled (AI may take over directly)") : t("人工控制", "Human controlled")) : connectionLabel(term.state)} · ${t("双击重命名", "Double-click to rename")}`}
                onClick={() => {
                  if (!isEditing) focusTerminal(term.id);
                }}
                onDoubleClick={(e) => {
                  if ((e.target as HTMLElement | null)?.closest(".stab-close")) return;
                  e.preventDefault();
                  focusTerminal(term.id);
                  startRename(term);
                }}
                onKeyDown={(e) => {
                  if (e.target !== e.currentTarget) return;
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    focusTerminal(term.id);
                  } else if (e.key === "F2") {
                    e.preventDefault();
                    startRename(term);
                  }
                }}
                onAuxClick={(e) => {
                  if (e.button === 1) {
                    e.preventDefault();
                    requestCloseTerminal(term.id);
                  }
                }}
              >
                <span className={`sdot ${dotState}`} />
                {isEditing ? (
                  <input
                    ref={renameInputRef}
                    type="text"
                    className="stab-rename-input"
                    aria-label={t("重命名 {label}", "Rename {label}", { label: defaultLabel })}
                    value={editingName}
                    maxLength={40}
                    placeholder={defaultLabel}
                    onClick={(e) => e.stopPropagation()}
                    onDoubleClick={(e) => e.stopPropagation()}
                    onChange={(e) => setEditingName(e.target.value)}
                    onBlur={() => {
                      if (skipBlurCommitRef.current) {
                        skipBlurCommitRef.current = false;
                        return;
                      }
                      commitRename();
                    }}
                    onKeyDown={(e) => {
                      e.stopPropagation();
                      if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                      if (e.key === "Enter") {
                        e.preventDefault();
                        skipBlurCommitRef.current = true;
                        commitRename();
                      } else if (e.key === "Escape") {
                        e.preventDefault();
                        cancelRename();
                      }
                    }}
                  />
                ) : (
                  <span className="stab-label">{label}</span>
                )}
                {isAiInput && !selected && (
                  <span className="stab-pill warn">
                    {term.control_mode ? t("AI 协作", "AI active") : t("AI 输入", "AI input")}
                  </span>
                )}
                {isHumanAssisting && !selected && (
                  <span className="stab-pill accent">{t("人工协助", "Assisting")}</span>
                )}
                {isLocked && <span className="stab-pill muted">{t("已禁止 AI", "AI blocked")}</span>}
                {isConfirmOpen && (
                  <span className="stab-pill accent">{t("已开放 AI", "AI open")}</span>
                )}
                {term.state === "closed" && (
                  <span className="stab-pill muted">{t("已结束", "Ended")}</span>
                )}
                {term.state !== "closing" && (
                  <button
                    type="button"
                    className="stab-close"
                    aria-label={
                      isClosed
                        ? t("移除 {label}", "Remove {label}", { label })
                        : t("关闭 {label}", "Close {label}", { label })
                    }
                    title={isClosed ? t("移除已结束终端", "Remove ended terminal") : t("关闭终端", "Close terminal")}
                    onClick={(e) => {
                      e.stopPropagation();
                      requestCloseTerminal(term.id);
                    }}
                  >
                    <Icon name="close" className="sm" />
                  </button>
                )}
              </div>
            );
          })}

          <button
            type="button"
            className="stab-add"
            aria-label={t("在 {name} 新建终端", "New terminal on {name}", { name: host.name })}
            title={
              isReady
                ? t("在 {name} 新建终端 ({key})", "New terminal on {name} ({key})", { name: host.name, key: isMac ? "⌘T" : "Ctrl+Shift+T" })
                : t("连接 {name} 并打开终端", "Connect to {name} and open terminal", { name: host.name })
            }
            onClick={() => void openNewTerminal(host)}
          >
            <Icon name="terminalPlus" className="sm" />
            {hostTerminals.length === 0 && <span>{t("新建终端", "New terminal")}</span>}
          </button>
          </div>

          <div className="session-fixed-tabs">
          <span className="stab-sep" aria-hidden="true" />

          <button
            type="button"
            role="tab"
            aria-selected={isFilesMode}
            className={`stab ${isFilesMode ? "active" : ""}`}
            onClick={() => setSessionView(host.id, "files")}
          >
            <Icon name="folder" className="sm" />
            <span className="stab-label">{t("文件", "Files")}</span>
            {sftpConflictCount > 0 ? (
              <span className="stab-pill warn num">
                {t("{n} 冲突", "{n} conflicts", { n: sftpConflictCount })}
              </span>
            ) : sftpActiveCount > 0 ? (
              <span className="stab-pill accent num">{sftpActiveCount}</span>
            ) : null}
          </button>

          <button
            type="button"
            role="tab"
            aria-selected={isOpsMode}
            className={`stab ${isOpsMode ? "active" : ""}`}
            onClick={() => setSessionView(host.id, "ops")}
          >
            <Icon name="activity" className="sm" />
            <span className="stab-label">{t("状态", "Status")}</span>
          </button>
          </div>
        </div>

        <div className="session-strip-right">
          <button
            type="button"
            className={`session-task-pill ${runningJobCount > 0 ? "accent" : ""}`}
            title={t("在「任务与回放」查看 {name} 的 AI 任务与历史", "View AI jobs and history for {name} in Jobs & Replay", { name: host.name })}
            onClick={() =>
              openHostTasks(host.id, undefined, { returnHostId: host.id })
            }
          >
            {runningJobCount > 0 ? (
              <>
                <span className="sdot running" />
                <span className="num">
                  {t("{n} 运行中 · AI 任务", "{n} running · AI jobs", { n: runningJobCount })}
                </span>
              </>
            ) : (
              <>
                <Icon name="clock" className="sm" />
                <span>{t("AI 任务", "AI jobs")}</span>
              </>
            )}
          </button>
          {isTerminalMode && activeTerm && activeTerm.state === "ready" && (
            <>
              <TerminalInputHandoff key={activeTerm.id} host={host} terminal={activeTerm} compact />
              <button
                type="button"
                className="tb-icon"
                aria-label={t("终端内搜索", "Find in terminal")}
                title={t("终端内搜索 ({key})", "Find in terminal ({key})", { key: isMac ? "⌘F" : "Ctrl+Shift+F" })}
                onClick={() => getTerminalHandle(activeTerm.id)?.openSearch()}
              >
                <Icon name="search" className="sm" />
              </button>
            </>
          )}

          {!isReady && connState !== "connecting" && (
            <button
              type="button"
              className="btn sm primary"
              onClick={() => {
                if (connState === "awaiting_user_action") {
                  if (hasTrust) openTrustForHost(host.id);
                  else if (hasMfa) openMfaForHost(host.id);
                  else void connectHost(host, { autoOpenTerminal: true });
                } else {
                  void connectHost(host, { autoOpenTerminal: true });
                }
              }}
            >
              {connState === "awaiting_user_action"
                ? hasTrust
                  ? t("核对指纹", "Verify fingerprint")
                  : hasMfa
                    ? t("完成 MFA", "Complete MFA")
                    : t("输入凭据", "Enter credentials")
                : t("连接主机", "Connect")}
            </button>
          )}
        </div>
      </div>

      <div className="host-session-body">
        {/* Floating overlays for session close confirmation and partial-close failure recovery */}
        {(confirmCloseSession || closeFailure) && (
          <div className="session-float-stack">
            {confirmCloseSession && (
              <div className="term-overlay warn" role="alert">
                <span>
                  {t(
                    "「{host}」有 {n} 个终端正在运行，关闭标签将结束这些终端。",
                    "\"{host}\" has {n} active terminal(s). Closing the tab will terminate them.",
                    { host: host.name, n: activeTermCount },
                  )}
                </span>
                <div className="inline-actions">
                  <button
                    type="button"
                    className="btn sm"
                    disabled={closingSession}
                    onClick={() => setConfirmCloseSessionHostId("")}
                  >
                    {t("取消", "Cancel")}
                  </button>
                  <button
                    type="button"
                    className="btn sm"
                    disabled={closingSession}
                    title={t(
                      "仅隐藏顶部标签，终端会继续在后台运行，可从左侧主机列表重新打开",
                      "Hide the tab only; terminals keep running in the background and can be reopened from the sidebar",
                    )}
                    onClick={() => void closeSessionTab(host.id, false)}
                  >
                    {t("后台保留运行", "Keep in background")}
                  </button>
                  <button
                    type="button"
                    className="btn sm danger"
                    disabled={closingSession}
                    onClick={() => void closeSessionTab(host.id, true)}
                  >
                    {closingSession ? t("正在结束…", "Closing…") : t("关闭并结束终端", "Close & terminate")}
                  </button>
                </div>
              </div>
            )}

            {closeFailure && (
              <div className="term-overlay danger session-failure-card" role="alert">
                <div className="session-failure-head">
                  <strong>
                    {t(
                      "以下 {n} 个终端未能关闭（会话已保留）",
                      "{n} terminal(s) could not be closed (session kept open)",
                      { n: closeFailure.items.length },
                    )}
                  </strong>
                  <button
                    type="button"
                    className="tb-icon"
                    aria-label={t("关闭错误提示", "Dismiss error")}
                    onClick={clearSessionCloseFailure}
                  >
                    <Icon name="close" className="sm" />
                  </button>
                </div>
                <ul className="session-failure-list">
                  {closeFailure.items.map((item) => {
                    const stillPresent = hostTerminals.some(
                      (term) => term.id === item.terminalId,
                    );
                    return (
                      <li key={item.terminalId}>
                        {stillPresent ? (
                          <button
                            type="button"
                            className="link-btn danger"
                            style={{ fontSize: "12px" }}
                            onClick={() => focusTerminal(item.terminalId)}
                          >
                            {item.label}
                          </button>
                        ) : (
                          <strong>{item.label}</strong>
                        )}
                        <span>{t("：{msg}", ": {msg}", { msg: item.message })}</span>
                      </li>
                    );
                  })}
                </ul>
                <div className="inline-actions">
                  <button
                    type="button"
                    className="btn sm danger"
                    disabled={closingSession}
                    onClick={() => void closeSessionTab(host.id, true)}
                  >
                    {closingSession ? t("重试中…", "Retrying…") : t("重试关闭剩余终端", "Retry closing remaining")}
                  </button>
                  <button
                    type="button"
                    className="btn sm"
                    disabled={closingSession}
                    onClick={() => void closeSessionTab(host.id, false)}
                  >
                    {t("后台保留运行", "Keep in background")}
                  </button>
                </div>
              </div>
            )}
          </div>
        )}

        {/* Keep ALL terminal instances mounted so xterm scrollback & VT state stay intact */}
        {hostTerminals.map((tv) => (
          <TerminalTab
            key={tv.id}
            host={host}
            terminal={tv}
            visible={visible && isTerminalMode && activeTerm?.id === tv.id}
          />
        ))}

        {/* Empty state when in terminal mode but host has no open terminals yet */}
        {isTerminalMode && hostTerminals.length === 0 && (
          <EmptyState
            icon="terminal"
            title={
              isReady
                ? t("{name} 已连接，尚无打开的终端", "{name} is connected — no open terminals", { name: host.name })
                : connState === "connecting"
                  ? t("正在连接 {name}…", "Connecting to {name}…", { name: host.name })
                  : connState === "awaiting_user_action"
                    ? t("{name} 等待确认或认证", "{name} requires verification or login", { name: host.name })
                    : t("{name} 尚未连接", "{name} is disconnected", { name: host.name })
            }
            action={
              <>
                <button
                  type="button"
                  className="btn primary"
                  disabled={connBusy}
                  onClick={() => {
                    if (connState === "connecting" && conn) {
                      void action(`conn:${conn.id}`, () => desktopCall("CloseConnection", conn.id));
                    } else if (isReady) {
                      void openNewTerminal(host);
                    } else if (connState === "awaiting_user_action") {
                      if (hasTrust) openTrustForHost(host.id);
                      else if (hasMfa) openMfaForHost(host.id);
                      else void connectHost(host, { autoOpenTerminal: true });
                    } else {
                      void connectHost(host, { autoOpenTerminal: true });
                    }
                  }}
                >
                  <Icon name={isReady ? "terminal" : "connect"} className="sm" />
                  <span>
                    {connState === "connecting"
                      ? t("取消连接", "Cancel connection")
                      : isReady
                        ? t("新建交互终端", "New terminal")
                        : connState === "awaiting_user_action"
                          ? hasTrust
                            ? t("核对指纹", "Verify fingerprint")
                            : hasMfa
                              ? t("完成 MFA", "Complete MFA")
                              : t("提供凭据", "Enter credentials")
                          : t("连接并打开终端", "Connect & open terminal")}
                  </span>
                </button>
                <button
                  type="button"
                  className="btn"
                  onClick={() =>
                    openHostTasks(host.id, undefined, { returnHostId: host.id })
                  }
                >
                  <Icon name="clock" className="sm" />
                  <span>{t("查看本机 AI 任务", "View AI jobs")}</span>
                </button>
              </>
            }
          >
            {conn?.state === "failed" && conn.error && <span className="msg-error" role="alert">{conn.error.message}<br /></span>}
            {host.user}@{host.address}:{host.port}
            {hostWorkspaces.length > 0
              ? t(" · 项目：{names}", " · Workspaces: {names}", {
                  names: hostWorkspaces.map((w) => w.name).join(isEn ? ", " : "、"),
                })
              : ""}
          </EmptyState>
        )}

        {/* SFTP File Browser sub-view */}
        <div
          className="sftp-panel-wrap"
          hidden={!isFilesMode}
          aria-label={t("{name} 文件", "{name} files", { name: host.name })}
        >
          <SFTPBrowser
            host={host}
            connectionID={primaryReadyConnId}
            connState={connState}
            visible={visible && isFilesMode}
            disabled={closingSession}
          />
        </div>

        {/* Host Status sub-view */}
        <div
          className="page-wrap"
          hidden={!isOpsMode}
          style={{ overflowY: "auto", padding: "16px 20px", gap: "14px" }}
          aria-label={t("{name} 状态", "{name} status", { name: host.name })}
        >
          {!primaryReadyConnId && (
            <div className="msg-notice" role="status" style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "10px", margin: 0 }}>
              <span>{t("连接主机后即可查看服务器实时状态。", "Connect to this host to view live server status.")}</span>
              <button
                type="button"
                className="btn sm primary"
                disabled={connState === "connecting"}
                onClick={() => void connectHost(host, { autoOpenTerminal: false })}
              >
                {connState === "connecting" ? t("正在连接…", "Connecting…") : t("连接主机", "Connect")}
              </button>
            </div>
          )}
          <HostPulse key={primaryReadyConnId} connectionID={primaryReadyConnId} visible={visible && isOpsMode} />
        </div>
      </div>
    </section>
  );
});

function hostTermsFind(list: TerminalView[], id: string) {
  return list.find((t) => t.id === id);
}
