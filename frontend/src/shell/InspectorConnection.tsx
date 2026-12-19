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
    | "activeHost"
    | "connsOpen"
    | "setConnsOpen"
    | "connSummaries"
    | "setConnSummaries"
    | "connPollError"
    | "conn"
    | "hostConns"
    | "jumpHost"
    | "dependents"
    | "busy"
    | "hasTrust"
    | "hasMfa"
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
    activeHost,
    connsOpen,
    setConnsOpen,
    connSummaries,
    setConnSummaries,
    connPollError,
    conn,
    hostConns,
    jumpHost,
    dependents,
    busy,
    hasTrust,
    hasMfa,
  } = model;
  const address = `${activeHost.user}@${activeHost.address}:${activeHost.port}`;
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
        <div className="insp-row insp-address">
          <code className="mono">{address}</code>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("复制连接地址", "Copy connection address")}
            title={t("复制连接地址", "Copy connection address")}
            onClick={() => void copyText(address, message("已复制连接地址", "Copied connection address"))}
          >
            <Icon name="copy" className="sm" />
          </button>
        </div>
        <div className="insp-row insp-route">
          <span>{t("连接方式", "Route")}</span>
          <span>
            {jumpHost ? t("经 {jump}", "Via {jump}", { jump: jumpHost.name })
              : activeHost.jump_host_id ? t("跳板机不可用", "Jump host unavailable")
              : activeHost.proxy_version ? "ProxyCommand" : t("直连", "Direct")}
            {dependents > 0 && t("（服务 {n} 台目标）", " (serves {n} targets)", { n: dependents })}
          </span>
        </div>
        <div className="insp-row">
          <span>{t("认证方式", "Authentication")}</span>
          <span>{authMethodLabel(activeHost.auth_method)}</span>
        </div>
        <div className="insp-row">
          <span>{t("凭据状态", "Credentials")}</span>
          <span className={activeHost.credential_status === "needs_update" ? "insp-credential-warning" : undefined}>
            {credentialStatusLabel(activeHost.credential_status)}
          </span>
        </div>

        {conn?.state !== "ready" && (
          <div className="insp-connection-actions">
            {conn?.state === "awaiting_user_action" ? (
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
              </>
            )}
          </div>
        )}

        {hostConns.length > 0 && (
          <details
            className="disclosure insp-connections"
            open={connsOpen}
            onToggle={(e) => setConnsOpen(e.currentTarget.open)}
          >
            <summary>
              <span>{t("SSH 连接（{n}）", "SSH connections ({n})", { n: hostConns.length })}</span>
              <Icon name="chevron" className="sm" />
            </summary>
            <div className="disclosure-body insp-connections-body">
              {connSummaries.length > 0 ? (
                <div className="insp-connection-list">
                  {connSummaries.map((c, idx) => (
                    <div className="insp-connection" key={c.id}>
                      <div className="insp-connection-details">
                        <div className="insp-connection-heading">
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
                        <div className="inset-sub" id={`connection-usage-${c.id}`}>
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
                        aria-describedby={`connection-usage-${c.id}`}
                        title={c.jobs > 0 || c.terminals > 0
                          ? t("结束任务或关闭终端后可断开", "Finish jobs or close terminals before disconnecting")
                          : undefined}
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
