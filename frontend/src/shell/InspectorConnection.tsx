import {
  authMethodLabel,
  desktopCall,
  credentialStatusLabel,
} from "../api";
import { ConnectionStateLabel } from "../features/hosts/ConnectionStateLabel";
import { Icon } from "../shared/ui/Icon";
import { formatDateLocale, useI18n, message } from "../shared/i18n";

import type { SessionInspectorModel } from "./useSessionInspector";

export function InspectorConnection({ model }: {
  model: Pick<SessionInspectorModel,
    "action"
    | "connectHost"
    | "openTrustForHost"
    | "openMfaForHost"
    | "refresh"
    | "busyKeys"
    | "copyText"
    | "pushToast"
    | "activeSession"
    | "activeHost"
    | "openHostTasks"
    | "openHostFiles"
    | "openHostTools"
    | "openNewTerminal"
    | "connsOpen"
    | "setConnsOpen"
    | "connSummaries"
    | "setConnSummaries"
    | "connPollError"
    | "conn"
    | "hostConns"
    | "readyConns"
    | "jumpHost"
    | "dependents"
    | "busy"
    | "hasTrust"
    | "hasMfa"
    | "onEditHost"
    | "onAddViaJump"
  >;
}) {
  const { t, locale } = useI18n();
  const {
    action,
    connectHost,
    openTrustForHost,
    openMfaForHost,
    refresh,
    busyKeys,
    copyText,
    pushToast,
    activeSession,
    activeHost,
    openHostTasks,
    openHostFiles,
    openHostTools,
    openNewTerminal,
    connsOpen,
    setConnsOpen,
    connSummaries,
    setConnSummaries,
    connPollError,
    conn,
    hostConns,
    readyConns,
    jumpHost,
    dependents,
    busy,
    hasTrust,
    hasMfa,
    onEditHost,
    onAddViaJump,
  } = model;
  return (
    <>
      {/* Section 1: Connection & Topology */}
      <div className="insp-sec">
        <div className="insp-label">
          <span>{t("连接与拓扑", "Connection & topology")}</span>
          {activeHost.production && (
            <span style={{ color: "var(--danger)" }}>{t("生产主机", "Production")}</span>
          )}
        </div>
        <div style={{ fontSize: "12px", color: "var(--ink-2)" }}>
          {jumpHost
            ? t("本机 → {jump} → ", "Local → {jump} → ", { jump: jumpHost.name })
            : t("直连 → ", "Direct → ")}
          <strong style={{ color: "var(--ink)" }}>{activeHost.name}</strong>
          {!jumpHost && dependents > 0
            ? t("（服务 {n} 台目标）", " (serves {n} targets)", { n: dependents })
            : ""}
        </div>
        <div style={{ display: "flex", alignItems: "center", gap: "6px" }}>
          <code
            className="mono"
            style={{
              fontSize: "11.5px",
              color: "var(--ink-3)",
              overflowWrap: "anywhere",
              flex: 1,
              minWidth: 0,
            }}
          >
            {activeHost.user}@{activeHost.address}:{activeHost.port} ·{" "}
            {authMethodLabel(activeHost.auth_method)}
          </code>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("复制连接地址", "Copy connection address")}
            title={t("复制连接地址", "Copy connection address")}
            onClick={() =>
              void copyText(
                `${activeHost.user}@${activeHost.address}:${activeHost.port}`,
                message("已复制连接地址", "Copied connection address"),
              )
            }
          >
            <Icon name="copy" className="sm" />
          </button>
        </div>
        <div className="insp-row">
          <span>{t("凭据状态", "Credentials")}</span>
          <span
            style={{
              fontSize: "12px",
              color:
                activeHost.credential_status === "needs_update"
                  ? "var(--danger)"
                  : "var(--ink-2)",
            }}
          >
            {credentialStatusLabel(activeHost.credential_status)}
          </span>
        </div>

        <div
          style={{
            display: "flex",
            gap: "6px",
            flexWrap: "wrap",
            marginTop: "2px",
          }}
        >
          {conn?.state === "ready" ? (
            <>
              <button
                type="button"
                className="btn sm"
                disabled={busy}
                onClick={() => void openNewTerminal(activeHost)}
              >
                {t("新建终端", "New terminal")}
              </button>
              <button
                type="button"
                className="btn sm"
                onClick={() =>
                  openHostTasks(activeHost.id, undefined, {
                    returnHostId: activeSession?.hostId,
                  })
                }
              >
                {t("AI 任务", "AI jobs")}
              </button>
              <button
                type="button"
                className="btn sm"
                disabled={busy}
                onClick={() =>
                  readyConns.length > 1
                    ? setConnsOpen((v) => !v)
                    : void action(`conn:${conn.id}`, () =>
                        desktopCall("CloseConnection", conn.id),
                      )
                }
              >
                {readyConns.length > 1
                  ? t("管理 {n} 连接", "Manage {n} conns", { n: readyConns.length })
                  : t("断开", "Disconnect")}
              </button>
            </>
          ) : conn?.state === "awaiting_user_action" ? (
            <>
              <button
                type="button"
                className="btn sm primary"
                disabled={busy}
                onClick={() =>
                  hasTrust
                    ? openTrustForHost(activeHost.id)
                    : hasMfa
                      ? openMfaForHost(activeHost.id)
                      : void connectHost(activeHost)
                }
              >
                {hasTrust
                  ? t("核对指纹", "Verify fingerprint")
                  : hasMfa
                    ? t("完成 MFA", "Complete MFA")
                    : t("提供凭据", "Enter credentials")}
              </button>
              <button
                type="button"
                className="btn sm"
                disabled={busy}
                onClick={() =>
                  void action(`conn:${conn.id}`, () =>
                    desktopCall("CloseConnection", conn.id),
                  )
                }
              >
                {t("取消连接", "Cancel")}
              </button>
            </>
          ) : conn?.state === "connecting" ? (
            <button
              type="button"
              className="btn sm"
              disabled={busy}
              onClick={() =>
                void action(`conn:${conn.id}`, () =>
                  desktopCall("CloseConnection", conn.id),
                )
              }
            >
              {t("取消连接", "Cancel")}
            </button>
          ) : (
            <>
              <button
                type="button"
                className="btn sm primary"
                disabled={busy}
                onClick={() =>
                  void connectHost(activeHost, { autoOpenTerminal: true })
                }
              >
                {t("连接主机", "Connect")}
              </button>
              <button
                type="button"
                className="btn sm"
                onClick={() =>
                  openHostTasks(activeHost.id, undefined, {
                    returnHostId: activeSession?.hostId,
                  })
                }
              >
                {t("AI 任务", "AI jobs")}
              </button>
            </>
          )}
        </div>

        <div
          style={{
            display: "flex",
            gap: "10px",
            flexWrap: "wrap",
            marginTop: "2px",
          }}
        >
          {!activeHost.jump_host_id && (
            <button
              type="button"
              className="link-btn"
              onClick={() => onAddViaJump(activeHost)}
            >
              {t("通过此主机添加目标…", "Add target via this host…")}
            </button>
          )}
          <button
            type="button"
            className="link-btn subtle"
            onClick={() => openHostFiles(activeHost.id)}
          >
            {t("文件管理", "Files")}
          </button>
          <button
            type="button"
            className="link-btn subtle"
            onClick={() => openHostTools(activeHost.id)}
          >
            {t("服务器状态", "Server status")}
          </button>
          <button
            type="button"
            className="link-btn subtle"
            onClick={() => onEditHost(activeHost)}
          >
            {t("配置主机", "Edit host")}
          </button>
        </div>
        {hostConns.length > 0 && (
          <details
            className="disclosure"
            style={{ marginTop: "6px", marginBottom: 0 }}
            open={connsOpen}
            onToggle={(e) => setConnsOpen(e.currentTarget.open)}
          >
            <summary>
              <span>{t("SSH 连接（{n}）", "SSH connections ({n})", { n: hostConns.length })}</span>
              <Icon name="chevron" className="sm" />
            </summary>
            <div
              className="disclosure-body"
              style={{ display: "flex", flexDirection: "column", gap: "8px" }}
            >
              <p className="footnote" style={{ margin: 0 }}>
                {t("有运行中的任务或终端时不可直接断开", "Cannot disconnect while jobs or terminals are active")}
              </p>
              {connSummaries.length > 0 ? (
                <div className="inset-group">
                  {connSummaries.map((c, idx) => (
                    <div className="inset-row" key={c.id}>
                      <div className="inset-row-text">
                        <div
                          style={{
                            display: "flex",
                            alignItems: "center",
                            gap: "6px",
                            flexWrap: "wrap",
                          }}
                        >
                          <strong title={c.id}>{t("连接 #{n}", "Conn #{n}", { n: idx + 1 })}</strong>
                          <ConnectionStateLabel state={c.state} />
                          {c.platform && (
                            <span
                              className="muted"
                              style={{ fontSize: "11px" }}
                            >
                              {c.platform}
                            </span>
                          )}
                        </div>
                        <div className="inset-sub">
                          {t("{jobs} 个任务 · {terms} 个终端", "{jobs} jobs · {terms} terminals", {
                            jobs: c.jobs,
                            terms: c.terminals,
                          })}
                          {c.created_at
                            ? ` · ${new Date(c.created_at).toLocaleTimeString(formatDateLocale(locale))}`
                            : ""}
                        </div>
                        {c.error && (
                          <div className="msg-error">{c.error.message}</div>
                        )}
                      </div>
                      <button
                        type="button"
                        className="btn sm"
                        disabled={
                          busy ||
                          busyKeys.has(`conn:${c.id}`) ||
                          c.state === "closed" ||
                          c.state === "failed" ||
                          c.jobs > 0 ||
                          c.terminals > 0
                        }
                        onClick={() =>
                          void action(`conn:${c.id}`, async () => {
                            await desktopCall("CloseConnection", c.id);
                            setConnSummaries(
                              await desktopCall(
                                "ConnectionSummaries",
                                activeHost.id,
                              ) ?? [],
                            );
                            await refresh();
                            pushToast(message("已断开指定连接", "Disconnected selected connection"));
                          })
                        }
                      >
                        {c.state === "connecting" ||
                        c.state === "awaiting_user_action"
                          ? t("取消", "Cancel")
                          : t("断开", "Disconnect")}
                      </button>
                    </div>
                  ))}
                </div>
              ) : (
                <p className="footnote" style={{ margin: 0 }}>
                  {t("正在读取连接状态…", "Loading connections…")}
                </p>
              )}
              {connPollError && (
                <p className="msg-error" style={{ margin: 0 }}>
                  {t("连接状态刷新失败：{error}", "Failed to refresh connections: {error}", { error: connPollError })}
                </p>
              )}
            </div>
          </details>
        )}
        {conn?.notice && (
          <p className="msg-warn" style={{ margin: 0 }}>
            {conn.notice}
          </p>
        )}
        {conn?.error && (
          <p className="msg-error" style={{ margin: 0 }}>
            {conn.error.message}
          </p>
        )}
      </div>

    </>
  );
}
