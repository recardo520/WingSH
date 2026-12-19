import { FormField, Toolbar } from "../../shared/patterns";
import { Button, Checkbox, Input, LinkButton } from "../../shared/ui/Controls";
import { useEffect, useRef, useState } from "react";
import {
  authMethodLabel,
  desktopCall,
  connectionForHost,
  credentialKindLabel,
  credentialStatusLabel,
  errorText,
  type AuthChallenge,
  type Host,
  type TrustItem,
} from "../../api";
import { Modal } from "../../shared/patterns/Modal";
import { translateBackendText, useI18n, message, useMessageState } from "../../shared/i18n";
import {
  type PendingConnectTracker,
  useCoreActions,
  useCoreSnapshot,
  useFeedbackStore,
} from "../../app/state/coreStore";
import {
  selectHasBlockingModal,
  useOverlayStore,
} from "../../app/state/stores/overlayStore";

export function ConnectFlowSheet({
  hasBlockingModal,
}: {
  hasBlockingModal?: boolean;
}) {
  const storeHasBlockingModal = useOverlayStore(selectHasBlockingModal);
  const {
    snapshot,
    hostMap,
    activeTrust,
    activeChallenge,
    connectSession,
    setConnectSession,
    pendingConnections,
    reconcilePendingConnections,
    completeReadyConnection,
    clearPreferredAuth,
    refresh,
    action,
  } = useCoreSnapshot();
  const busyKeys = useFeedbackStore((s) => s.busyKeys);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const isBusy = (key: string) => busyKeys.has(key);

  if (hasBlockingModal ?? storeHasBlockingModal) return null;

  // Priority 1: Host key / jump host key trust confirmation
  if (activeTrust) {
    const conn = snapshot?.connections.find(
      (c) => c.id === activeTrust.connection_id,
    );
    const trustHost = hostMap.get(activeTrust.host_id);
    const targetHost = conn ? hostMap.get(conn.host_id) : undefined;
    const isJumpTrust = Boolean(
      targetHost && activeTrust.host_id !== targetHost.id,
    );
    return (
      <TrustConfirmDialog
        key={`${activeTrust.connection_id}:${activeTrust.host_id}:${activeTrust.fingerprint}`}
        trust={activeTrust}
        trustHost={trustHost}
        targetHost={targetHost}
        isJumpTrust={isJumpTrust}
        busy={isBusy(`conn:${activeTrust.connection_id}`)}
        onReject={() => {
          return action(`conn:${activeTrust.connection_id}`, async () => {
            await desktopCall("CloseConnection", activeTrust.connection_id);
            pendingConnections.forget(activeTrust.connection_id);
            clearPreferredAuth();
          });
        }}
        onAccept={() => {
          return action(`conn:${activeTrust.connection_id}`, async () => {
            const prevPending = pendingConnections.get(activeTrust.connection_id);
            const accepted = await desktopCall(
              "AcceptTrust",
              activeTrust.connection_id,
              activeTrust.fingerprint,
            );
            const matchedPending =
              prevPending &&
              prevPending.connectionID === activeTrust.connection_id;
            const mode = matchedPending ? prevPending.mode : "connect";
            const autoOpenTerminal = matchedPending
              ? prevPending.autoOpenTerminal
              : undefined;
            const tracker: PendingConnectTracker = {
              hostID: accepted.host_id,
              connectionID: accepted.id,
              mode,
              autoOpenTerminal,
            };
            pendingConnections.track(tracker);
            clearPreferredAuth();
            pushToast(
              message("已信任主机指纹，继续握手…", "Host fingerprint trusted, continuing handshake…"),
            );
            if (accepted.state === "ready") {
              completeReadyConnection(tracker);
            } else if (
              accepted.state === "awaiting_user_action" &&
              accepted.error?.code === "AUTH_USER_ACTION_REQUIRED"
            ) {
              const target = hostMap.get(accepted.host_id);
              if (target) {
                setConnectSession({
                  host: target,
                  mode,
                  connectionID: accepted.id,
                });
              }
            } else {
              reconcilePendingConnections();
            }
          });
        }}
      />
    );
  }

  // Priority 2: Keyboard-interactive MFA challenge
  if (activeChallenge) {
    const challengeConn = snapshot?.connections.find(
      (c) => c.id === activeChallenge.connection_id,
    );
    const challengeHost = hostMap.get(activeChallenge.host_id);
    const targetHost =
      challengeConn && challengeConn.host_id !== activeChallenge.host_id
        ? hostMap.get(challengeConn.host_id)
        : undefined;
    return (
      <MfaChallengeDialog
        key={activeChallenge.id}
        challenge={activeChallenge}
        hostName={challengeHost?.name ?? activeChallenge.host_id}
        targetHostName={targetHost?.name}
        onDone={async () => {
          clearPreferredAuth();
          await refresh();
        }}
      />
    );
  }

  // Priority 3: Password / private key passphrase credential prompt
  if (connectSession) {
    const targetHost = hostMap.get(connectSession.host.id) ?? connectSession.host;
    const connectConn =
      snapshot?.connections.find((c) => c.id === connectSession.connectionID) ??
      connectionForHost(snapshot?.connections ?? [], targetHost.id);
    const detailHostID =
      connectConn?.error?.code === "AUTH_USER_ACTION_REQUIRED" &&
      typeof connectConn.error.details?.host_id === "string"
        ? connectConn.error.details.host_id
        : connectSession.authHostID ?? "";
    const authHost = detailHostID
      ? hostMap.get(detailHostID) ?? targetHost
      : targetHost;
    const jumpHost = targetHost.jump_host_id
      ? hostMap.get(targetHost.jump_host_id)
      : undefined;
    const credentialReason =
      connectConn?.error?.code === "AUTH_USER_ACTION_REQUIRED" &&
      typeof connectConn.error.details?.reason === "string"
        ? connectConn.error.details.reason
        : "";
    const isMissingCredential = credentialReason === "missing";

    return (
      <CredentialDialog
        key={`${targetHost.id}:${authHost.id}:${connectSession.mode}:${connectSession.connectionID ?? ""}`}
        host={targetHost}
        mode={connectSession.mode}
        authHost={authHost}
        jumpHost={jumpHost}
        credentialReason={credentialReason}
        initialNotice={
          isMissingCredential ? (connectConn?.error?.message ?? "") : ""
        }
        initialError={
          !isMissingCredential &&
          connectConn?.error?.code === "AUTH_USER_ACTION_REQUIRED"
            ? connectConn.error.message
            : ""
        }
        connecting={connectConn?.state === "connecting"}
        close={() => {
          void action(`conn:${connectSession.connectionID}`, async () => {
            if (connectSession.connectionID) {
              await desktopCall("CloseConnection", connectSession.connectionID);
              pendingConnections.forget(connectSession.connectionID);
            }
            setConnectSession(null);
          });
        }}
        save={async (secret, remember, targetAuthHostID) => {
          const prevAutoOpen = pendingConnections.get(connectSession.connectionID ?? "")?.autoOpenTerminal;
          if (secret) {
            await desktopCall(
              "StoreAuthenticationSecret",
              targetAuthHostID,
              secret,
              remember,
            );
          }
          if (
            connectSession.mode === "expand" &&
            connectConn?.state === "awaiting_user_action" &&
            connectConn.error?.code === "AUTH_USER_ACTION_REQUIRED"
          ) {
            await desktopCall("CloseConnection", connectConn.id);
            pendingConnections.forget(connectConn.id);
          }
          const conn =
            connectSession.mode === "expand"
              ? await desktopCall(
                  "ExpandTerminalConnection",
                  targetHost.id,
                )
              : await desktopCall("Connect", targetHost.id, "");
          if (connectSession.connectionID && connectSession.connectionID !== conn.id) pendingConnections.forget(connectSession.connectionID);
          const tracker: PendingConnectTracker = {
            hostID: targetHost.id,
            connectionID: conn.id,
            mode: connectSession.mode,
            autoOpenTerminal: prevAutoOpen,
          };
          pendingConnections.track(tracker);
          if (conn.state === "ready") {
            completeReadyConnection(tracker);
          } else {
            reconcilePendingConnections();
          }
          const latest = await refresh();
          reconcilePendingConnections(latest);
          const currentConn = (latest ?? undefined)?.connections.find(item => item.id === conn.id) ?? conn;
          if (
            currentConn.state === "awaiting_user_action" &&
            currentConn.error?.code === "AUTH_USER_ACTION_REQUIRED"
          ) {
            setConnectSession({
              host: targetHost,
              mode: connectSession.mode,
              connectionID: conn.id,
              authHostID: typeof currentConn.error.details?.host_id === "string" ? currentConn.error.details.host_id : targetHost.id,
            });
            const nextHostID =
              typeof currentConn.error.details?.host_id === "string"
                ? currentConn.error.details.host_id
                : "";
            if (nextHostID && nextHostID !== targetAuthHostID) {
              return;
            }
            throw currentConn.error;
          }
          if (currentConn.state === "ready" || currentConn.state === "failed" || currentConn.state === "closed") setConnectSession(null);
          else setConnectSession({ host: targetHost, mode: connectSession.mode, connectionID: conn.id, authHostID: targetAuthHostID });
        }}
      />
    );
  }

  return null;
}

function TrustConfirmDialog({
  trust,
  trustHost,
  targetHost,
  isJumpTrust,
  busy,
  onReject,
  onAccept,
}: {
  trust: TrustItem;
  trustHost?: Host;
  targetHost?: Host;
  isJumpTrust: boolean;
  busy: boolean;
  onReject: () => Promise<boolean>;
  onAccept: () => Promise<boolean>;
}) {
  const { t } = useI18n();
  const title = isJumpTrust
    ? t("跳板指纹确认 · {name}", "Verify Jump Host Key · {name}", {
        name: trustHost?.name ?? trust.host_id,
      })
    : trust.type_changed
      ? t("收到另一类型的未信任密钥", "Untrusted Key of Different Type")
      : trust.changed
        ? t("主机密钥已变化", "Host Key Changed")
        : t("确认首次主机指纹", "Verify New Host Fingerprint");

  const [pending, setPending] = useState<"accept" | "reject" | null>(null);
  async function respond(choice: "accept" | "reject") {
    if (busy) return;
    setPending(choice);
    try {
      await (choice === "accept" ? onAccept() : onReject());
    } finally {
      setPending(null);
    }
  }

  const previousFingerprint = trustHost?.fingerprint ?? targetHost?.fingerprint;

  return (
    <Modal title={title} close={() => void respond("reject")} busy={busy} size="sm" hideBanner>
      <div className="dialog-body">
        {isJumpTrust && trustHost && targetHost && (
          <div className="path-strip" aria-label={t("连接路径", "Connection path")}>
            <span className="path-node">{t("本机", "Local")}</span>
            <span className="path-arrow" aria-hidden="true">→</span>
            <span className="path-node active-hop">
              <strong>{trustHost.name}</strong>
              <small>{t("核对指纹", "Verify key")}</small>
            </span>
            <span className="path-arrow" aria-hidden="true">→</span>
            <span className="path-node target">
              <strong>{targetHost.name}</strong>
              <small>{t("目标", "Target")}</small>
            </span>
          </div>
        )}

        <p style={{ margin: "0 0 var(--space-10)", fontSize: "var(--text-body)", color: "var(--ink-2)" }}>
          {isJumpTrust && trustHost
            ? t(
                "正在经由跳板主机 {endpoint} 连接目标「{target}」。请通过独立可信渠道核对跳板机指纹后确认。",
                "Connecting to \"{target}\" via jump host {endpoint}. Verify the jump host fingerprint through an independent trusted channel before continuing.",
                {
                  endpoint: `${trustHost.user}@${trustHost.address}:${trustHost.port}`,
                  target: targetHost?.name ?? "",
                },
              )
            : trustHost
              ? trust.changed || trust.type_changed
                ? t(
                    "连接 {endpoint} 时收到变化后的主机密钥，请核对指纹后确认。",
                    "Received a changed host key while connecting to {endpoint}. Verify the fingerprint before continuing.",
                    {
                      endpoint: `${trustHost.user}@${trustHost.address}:${trustHost.port}`,
                    },
                  )
                : t(
                    "连接 {endpoint} 时收到首次主机密钥，请核对指纹后确认。",
                    "Received a new host key while connecting to {endpoint}. Verify the fingerprint before continuing.",
                    {
                      endpoint: `${trustHost.user}@${trustHost.address}:${trustHost.port}`,
                    },
                  )
              : t(
                  "请通过独立可信渠道核对下方主机指纹，确认无误后允许继续连接。",
                  "Verify the host fingerprint below through an independent trusted channel before continuing.",
                )}
        </p>

        {(trust.changed || trust.type_changed) && (
          <div className="msg-warn" role="alert" style={{ marginBottom: "var(--space-10)", marginTop: 0 }}>
            {trust.type_changed
              ? t(
                  "警告：远端返回了与此前不同密钥类型的公钥，请务必核实服务器是否更换了 SSH 主机密钥，排除中间人攻击风险。",
                  "Warning: The server presented a public key of a different type than previously trusted. Confirm that the SSH host key was intentionally replaced to rule out a MITM attack.",
                )
              : t(
                  "警告：远端主机密钥指纹与本地已信任记录不一致！仅在确认服务器已重装或轮换密钥时信任。",
                  "Warning: The remote host key fingerprint does not match the trusted record! Only trust this if the server was rebuilt or its host key was rotated.",
                )}
          </div>
        )}

        <div className="inset-group">
          <div className="inset-block">
            <span className="insp-label">{t("本次收到的 SHA256 指纹", "Received SHA256 fingerprint")}</span>
            <code
              style={{
                fontSize: "var(--text-small)",
                color: "var(--ink)",
                overflowWrap: "anywhere",
                userSelect: "text",
              }}
            >
              {trust.fingerprint}
            </code>
          </div>
          {previousFingerprint && (
            <div className="inset-block">
              <span className="insp-label">{t("本地原已信任指纹", "Previously trusted fingerprint")}</span>
              <code
                style={{
                  fontSize: "var(--text-small)",
                  color: "var(--ink-3)",
                  overflowWrap: "anywhere",
                  userSelect: "text",
                }}
              >
                {previousFingerprint}
              </code>
            </div>
          )}
        </div>
      </div>

      <div className="dialog-foot">
        <Button loading={pending === "reject"} disabled={busy} onClick={() => void respond("reject")}>
          {t("拒绝并断开", "Reject & Disconnect")}
        </Button>
        <Button
          variant={trust.changed || trust.type_changed ? "warn" : "primary"}
          disabled={busy}
          loading={pending === "accept"}
          onClick={() => void respond("accept")}
        >
          {pending === "accept" ? t("确认中…", "Confirming…") : t("已核对，信任指纹", "Verified, Trust Fingerprint")}
        </Button>
      </div>
    </Modal>
  );
}

function MfaChallengeDialog({
  challenge,
  hostName,
  targetHostName,
  onDone,
}: {
  challenge: AuthChallenge;
  hostName: string;
  targetHostName?: string;
  onDone: () => Promise<void>;
}) {
  const { t, locale } = useI18n();
  const [answers, setAnswers] = useState<string[]>(() =>
    challenge.questions.map(() => ""),
  );
  const [pending, setPending] = useState<"cancel" | "submit" | null>(null);
  const busy = pending !== null;
  const [error, setError] = useState("");

  const cancelChallenge = async () => {
    setPending("cancel");
    setError("");
    try {
      await desktopCall(
        "AnswerAuthentication",
        challenge.connection_id,
        challenge.id,
        null,
      );
      await onDone();
    } catch (err) {
      setError(errorText(err));
      setPending(null);
    }
  };

  return (
    <Modal
      title={
        targetHostName
          ? t("跳板交互式认证 · {host}", "Jump Host Interactive Auth · {host}", { host: hostName })
          : t("交互式认证 · {host}", "Interactive Auth · {host}", { host: hostName })
      }
      close={() => void cancelChallenge()}
      busy={busy}
      size="sm"
      hideBanner
    >
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setPending("submit");
          setError("");
          try {
            await desktopCall(
              "AnswerAuthentication",
              challenge.connection_id,
              challenge.id,
              answers,
            );
            await onDone();
          } catch (err) {
            setError(errorText(err));
            setPending(null);
          }
        }}
      >
        <div className="dialog-body">
          {targetHostName && (
            <div className="msg-notice" role="status" style={{ marginTop: 0, marginBottom: "var(--space-12)" }}>
              {t(
                "正在经由跳板主机「{host}」连接目标「{target}」，当前需要完成跳板机的一次性验证。",
                "Connecting to \"{target}\" via jump host \"{host}\". Complete the jump host one-time verification.",
                { host: hostName, target: targetHostName },
              )}
            </div>
          )}
          {challenge.name && (
            <p style={{ margin: "0 0 var(--space-6)", fontWeight: "var(--weight-strong)", fontSize: "var(--text-control)" }}>
              {challenge.name}
            </p>
          )}
          {challenge.instruction && (
            <p
              style={{
                margin: "0 0 var(--space-12)",
                fontSize: "var(--text-small)",
                color: "var(--ink-2)",
                whiteSpace: "pre-wrap",
              }}
            >
              {challenge.instruction}
            </p>
          )}
          {challenge.questions.length > 0 ? (
            challenge.questions.map((question, idx) => (
              <FormField key={idx}>
                <label>{question}</label>
                <Input
                  type={challenge.echo[idx] ? "text" : "password"}
                  autoFocus={idx === 0}
                  autoComplete="one-time-code"
                  value={answers[idx] ?? ""}
                  onChange={(e) => {
                    const next = [...answers];
                    next[idx] = e.target.value;
                    setAnswers(next);
                  }}
                />
              </FormField>
            ))
          ) : (
            <p className="footnote" style={{ marginBottom: "var(--space-10)" }}>
              {t("服务器发送了交互式通知，点击“继续”完成验证。", "The server sent an interactive notice. Click Continue to proceed.")}
            </p>
          )}
          <p className="footnote">
            {t(
              "认证答案仅发送给本次 SSH 握手，不会被写入日志或暴露给 AI。",
              "Responses are sent only to this SSH handshake and are never logged or exposed to AI.",
            )}
          </p>
          {error && (
            <p className="msg-error" role="alert">
              {translateBackendText(error, locale)}
            </p>
          )}
        </div>
        <div className="dialog-foot">
          <Button
            loading={pending === "cancel"} disabled={busy}
            onClick={() => void cancelChallenge()}
          >
            {t("取消验证", "Cancel")}
          </Button>
          <Button type="submit" variant="primary" loading={pending === "submit"} disabled={busy}>
            {pending === "submit"
              ? t("提交中…", "Submitting…")
              : challenge.questions.length
                ? t("提交验证", "Submit")
                : t("继续", "Continue")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function CredentialDialog({
  host,
  mode = "connect",
  authHost,
  jumpHost,
  close,
  save,
  credentialReason = "",
  initialNotice = "",
  initialError = "",
  connecting = false,
}: {
  host: Host;
  mode?: "connect" | "expand";
  authHost?: Host;
  jumpHost?: Host;
  close: () => void;
  save: (
    secret: string,
    remember: boolean,
    targetAuthHostID: string,
  ) => Promise<void>;
  credentialReason?: string;
  initialNotice?: string;
  initialError?: string;
  connecting?: boolean;
}) {
  const { t, locale } = useI18n();
  const effectiveAuthHost = authHost ?? host;
  const { refresh: refreshCredentials } = useCoreActions();
  const isJumpCredential = effectiveAuthHost.id !== host.id;
  const authMethod = effectiveAuthHost.auth_method || "password";
  const needsSecret = authMethod === "password" || authMethod === "private_key";
  const missingAgentFingerprint =
    authMethod === "agent" && !effectiveAuthHost.agent_fingerprint?.trim();

  const [error, setError] = useState(initialError);
  const [info, setInfo] = useMessageState();
  const [pending, setPending] = useState<"load" | "forget" | "connect" | null>(null);
  const busy = pending !== null;
  const submitting = pending === "connect" || (!busy && connecting);
  const secretInputRef = useRef<HTMLInputElement>(null);
  const [remember, setRemember] = useState(
    effectiveAuthHost.credential_status !== "session",
  );
  useEffect(() => { setError(initialError); }, [initialError]);

  const loadStoredCredentialAndConnect = async () => {
    setPending("load");
    setError("");
    setInfo("");
    try {
      await desktopCall("LoadAuthenticationSecret", effectiveAuthHost.id);
      await save("", false, effectiveAuthHost.id);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setPending(null);
    }
  };

  const forgetSecret = async () => {
    setPending("forget");
    setError("");
    setInfo("");
    try {
      await desktopCall("ForgetAuthenticationSecret", effectiveAuthHost.id);
      if (secretInputRef.current) secretInputRef.current.value = "";
      await refreshCredentials();
      setInfo(
        message("已忘记「{name}」的密码或私钥口令。", "Forgot password or key passphrase for \"{name}\".", {
          name: effectiveAuthHost.name,
        }),
      );
    } catch (err) {
      setError(errorText(err));
    } finally {
      setPending(null);
    }
  };

  return (
    <Modal
      title={
        mode === "expand"
          ? t("新增连接 · {name}", "New Connection · {name}", { name: host.name })
          : t("连接 {name}", "Connect to {name}", { name: host.name })
      }
      close={close}
      busy={busy}
      size="sm"
      hideBanner
    >
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          if (credentialReason === "missing_key" || missingAgentFingerprint) return;
          const data = new FormData(e.currentTarget);
          setPending("connect");
          setError("");
          setInfo("");
          try {
            await save(
              needsSecret ? String(data.get("password") ?? "") : "",
              needsSecret && remember,
              effectiveAuthHost.id,
            );
          } catch (err) {
            setError(errorText(err));
          } finally {
            setPending(null);
          }
        }}
      >
        <div className="dialog-body">
          {jumpHost && (
            <div className="path-strip" aria-label={t("连接路径", "Connection path")}>
              <span className="path-node">{t("本机", "Local")}</span>
              <span className="path-arrow" aria-hidden="true">→</span>
              <span
                className={`path-node ${isJumpCredential ? "active-hop" : "done-hop"}`}
                title={`${jumpHost.user}@${jumpHost.address}:${jumpHost.port}`}
              >
                <strong>{jumpHost.name}</strong>
                <small>{isJumpCredential ? t("当前认证", "Authenticating") : t("跳板就绪", "Jump ready")}</small>
              </span>
              <span className="path-arrow" aria-hidden="true">→</span>
              <span
                className={`path-node target ${!isJumpCredential ? "active-hop" : ""}`}
                title={`${host.user}@${host.address}:${host.port}`}
              >
                <strong>{host.name}</strong>
                <small>{!isJumpCredential ? t("当前认证", "Authenticating") : t("目标", "Target")}</small>
              </span>
            </div>
          )}

          <div
            style={{
              display: "flex",
              alignItems: "center",
              justifyContent: "space-between",
              gap: "var(--space-8)",
              marginBottom: "var(--space-10)",
              fontSize: "var(--text-small)",
            }}
          >
            <code style={{ color: "var(--ink)", overflowWrap: "anywhere" }}>
              {effectiveAuthHost.user}@{effectiveAuthHost.address}:
              {effectiveAuthHost.port}
            </code>
            <span className="muted" style={{ flex: "none" }}>
              {authMethodLabel(effectiveAuthHost.auth_method)}
            </span>
          </div>

          {needsSecret && isJumpCredential ? (
            <div className="msg-notice" role="status" style={{ marginTop: 0, marginBottom: "var(--space-12)" }}>
              {authMethod === "private_key"
                ? t(
                    "需要补充跳板主机「{jump}」的私钥口令，验证后将继续连接目标「{target}」。",
                    "Enter the key passphrase for jump host \"{jump}\" to continue connecting to \"{target}\".",
                    { jump: effectiveAuthHost.name, target: host.name },
                  )
                : t(
                    "需要补充跳板主机「{jump}」的密码，验证后将继续连接目标「{target}」。",
                    "Enter the password for jump host \"{jump}\" to continue connecting to \"{target}\".",
                    { jump: effectiveAuthHost.name, target: host.name },
                  )}
            </div>
          ) : needsSecret && jumpHost ? (
            <div className="msg-notice" role="status" style={{ marginTop: 0, marginBottom: "var(--space-12)" }}>
              {authMethod === "private_key"
                ? t(
                    "跳板主机「{jump}」配置已就绪，请提供目标主机「{target}」的私钥口令。",
                    "Jump host \"{jump}\" is ready. Enter the key passphrase for target host \"{target}\".",
                    { jump: jumpHost.name, target: host.name },
                  )
                : t(
                    "跳板主机「{jump}」配置已就绪，请提供目标主机「{target}」的密码。",
                    "Jump host \"{jump}\" is ready. Enter the password for target host \"{target}\".",
                    { jump: jumpHost.name, target: host.name },
                  )}
            </div>
          ) : initialNotice && !error && !missingAgentFingerprint ? (
            <div className="msg-notice" role="status" style={{ marginTop: 0, marginBottom: "var(--space-12)" }}>
              {translateBackendText(initialNotice, locale)}
            </div>
          ) : null}

          {needsSecret ? (
            credentialReason === "missing_key" ? (
              <div className="msg-warn" role="alert" style={{ marginTop: 0, marginBottom: "var(--space-10)" }}>
                {t(
                  "当前主机尚未保存私钥，请导入私钥文件或粘贴私钥内容后再连接。",
                  "No private key is saved for this host. Import or paste a private key before connecting.",
                )}
              </div>
            ) : (
            <>
              <FormField>
                <label htmlFor="connect-auth-secret" style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "var(--space-8)" }}>
                  <span>
                    {authMethod === "private_key"
                      ? isJumpCredential
                        ? t("跳板「{name}」私钥解密口令", "Jump host \"{name}\" key passphrase", {
                            name: effectiveAuthHost.name,
                          })
                        : t("私钥解密口令", "Key passphrase")
                      : isJumpCredential
                        ? t("跳板「{name}」登录密码", "Jump host \"{name}\" login password", {
                            name: effectiveAuthHost.name,
                          })
                        : t("登录密码", "Login password")}
                  </span>
                  <span
                    className={`stab-pill ${
                      effectiveAuthHost.credential_status === "needs_update"
                        ? "warn"
                        : effectiveAuthHost.credential_status === "saved"
                          ? "accent"
                          : "muted"
                    }`}
                  >
                    {credentialKindLabel(effectiveAuthHost.credential_kind)} ·{" "}
                    {credentialStatusLabel(effectiveAuthHost.credential_status)}
                  </span>
                </label>
                <Input
                  id="connect-auth-secret"
                  ref={secretInputRef}
                  name="password"
                  type="password"
                  autoFocus
                  autoComplete="current-password"
                  placeholder={
                    credentialReason === "rejected"
                      ? t("请输入更新后的凭据重试", "Enter updated credentials to retry")
                      : authMethod === "private_key"
                        ? t("未加密私钥或已有凭据可留空", "Leave blank if key is unencrypted or already saved")
                        : t("请输入登录密码", "Enter login password")
                  }
                />
              </FormField>
              {credentialReason === "credential_store_error" && (
                <div className="msg-warn" role="alert" style={{ marginTop: 0, marginBottom: "var(--space-10)" }}>
                  {t(
                    "暂时无法读取 WingSH 本地保存的凭据。请检查本地数据目录后重试；也可输入凭据并取消勾选「记住」，仅用于本次运行。",
                    "Unable to read locally saved WingSH credentials. Check the local data directory and retry, or enter credentials with Remember unchecked for this session only.",
                  )}
                </div>
              )}
              <label className="checkbox-row">
                <Checkbox
                  name="remember_secret"
                  checked={remember}
                  onChange={(e) => setRemember(e.target.checked)}
                />
                <span>
                  {authMethod === "private_key"
                    ? t("记住私钥口令", "Remember passphrase")
                    : t("记住密码", "Remember password")}
                </span>
              </label>
              <p className="footnote" style={{ marginBottom: "var(--space-10)" }}>
                {remember
                  ? t(
                      "加密保存在 WingSH 本地凭据库中，下次连接自动使用。",
                      "Stored encrypted in WingSH local credential storage and reused automatically on next connection.",
                    )
                  : t(
                      "新输入的密码或口令仅保留至应用退出。已记住的凭据需通过「忘记」按钮删除。",
                      "Newly entered passwords or passphrases are kept only until the app exits. Use Forget to remove saved credentials.",
                    )}
              </p>
              <Toolbar layout="inline" style={{ marginBottom: "var(--space-10)" }}>
                {credentialReason === "credential_store_error" && (
                  <Button
                    size="sm"
                    loading={pending === "load"} disabled={busy || connecting}
                    onClick={() => void loadStoredCredentialAndConnect()}
                  >
                    {jumpHost
                      ? t("重试读取「{name}」的凭据", "Retry loading credentials for \"{name}\"", {
                          name: effectiveAuthHost.name,
                        })
                      : t("重试读取并连接", "Retry loading & connect")}
                  </Button>
                )}
                <LinkButton
                  tone="subtle"
                  loading={pending === "forget"} disabled={busy || connecting}
                  onClick={() => void forgetSecret()}
                >
                  {authMethod === "private_key"
                    ? t("忘记私钥口令", "Forget passphrase")
                    : t("忘记密码", "Forget password")}
                </LinkButton>
              </Toolbar>
            </>
            )
          ) : missingAgentFingerprint ? (
            <div className="msg-warn" role="alert" style={{ marginTop: 0, marginBottom: "var(--space-10)" }}>
              {t(
                "当前主机尚未指定 SSH Agent 公钥指纹，请先前往「{name}」主机配置读取并选择公钥。",
                "No SSH Agent public key fingerprint is configured for \"{name}\". Open host settings to load and select a key.",
                { name: effectiveAuthHost.name },
              )}
            </div>
          ) : (
            <p className="footnote" style={{ marginBottom: "var(--space-10)" }}>
              {authMethod === "agent"
                ? t(
                    "当前主机使用 SSH Agent 认证，点击下方按钮将直接尝试建立连接。",
                    "This host uses SSH Agent authentication. Click below to start connecting.",
                  )
                : t(
                    "当前主机使用交互式 MFA 认证，发起连接后请在弹出的挑战窗口中完成验证。",
                    "This host uses Interactive MFA. Complete verification in the prompt that appears after connecting.",
                  )}
            </p>
          )}

          <p className="footnote">
            {t(
              "新指纹或变化的指纹（含跳板主机指纹）会在连接时自动弹出核对窗口。",
              "New or changed host fingerprints (including jump hosts) will automatically prompt for verification.",
            )}
          </p>
          {info && (
            <p className="msg-success" role="status">
              {info}
            </p>
          )}
          {error && (
            <p className="msg-error" role="alert">
              {translateBackendText(error, locale)}
            </p>
          )}
        </div>
        <div className="dialog-foot">
          <Button disabled={busy} onClick={close}>
            {t("取消", "Cancel")}
          </Button>
          {credentialReason === "missing_key" || missingAgentFingerprint ? (
            <Button
              variant="primary"
              disabled={busy}
              onClick={() => {
                close();
                useOverlayStore.getState().openEditHost(effectiveAuthHost);
              }}
            >
              {credentialReason === "missing_key"
                ? t("前往导入私钥", "Import private key")
                : t("前往配置 Agent 公钥", "Configure Agent key")}
            </Button>
          ) : (
            <Button type="submit" variant="primary" loading={submitting} disabled={busy || connecting}>
              {submitting
                ? t("连接中…", "Connecting…")
                : isJumpCredential
                  ? t("继续连接", "Continue")
                  : mode === "expand"
                    ? t("建立新连接", "Open Connection")
                    : t("连接", "Connect")}
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}
