import { Toolbar } from "../../shared/patterns";
import { Button } from "../../shared/ui/Controls";
import { useOverlayStore } from "../../app/state/stores/overlayStore";
import { RequestCountdown, RequestGroup } from "./RequestGroup";
import { useState } from "react";
import {
  desktopCall,
  connectRequestMethodLabel,
  hostPolicyLabel,
  errorText,
  type ConnectRequestItem,
  type Host,
} from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { AICaller } from "../jobs";
import { useI18n, message } from "../../shared/i18n";
import {
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
} from "../../app/state/coreStore";

type Decision = "connect_once" | "connect_and_enable" | "reject";

export function ConnectRequestBanner() {
  const { t, isEn, locale } = useI18n();
  const pendingConnectRequests = useCoreDataStore(
    (s) => s.snapshot?.pending_connect_requests,
  );
  const openEditHost = useOverlayStore(s => s.openEditHost);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const { refresh } = useCoreActions();
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const [pending, setPending] = useState<{ id: string; decision: Decision } | null>(null);
  const [errById, setErrById] = useState<Record<string, string>>({});

  const requests = (pendingConnectRequests ?? []).filter(
    (r) => r.state === "pending" || r.state === "connecting",
  );

  if (!requests.length) return null;

  const respond = async (
    req: ConnectRequestItem,
    decision: Decision,
  ) => {
    if (pending) return;
    setPending({ id: req.request_id, decision });
    setErrById((prev) => {
      if (!(req.request_id in prev)) return prev;
      const next = { ...prev };
      delete next[req.request_id];
      return next;
    });
    try {
      const result = await desktopCall(
        "RespondConnectRequest",
        req.request_id,
        decision,
      );
      const latest = await refresh();
      const targetHost: Host | undefined =
        latest?.hosts.find((h) => h.id === req.host_id) ?? hostMap.get(req.host_id);
      if (result.request.state === "cancelled" || result.request.state === "expired") {
        pushToast(
          decision === "connect_and_enable"
            ? message(
                "已为「{host}」开启按需连接；原请求已结束，不会继续执行",
                "Enabled on-demand connect for \"{host}\"; the original request already ended and will not run.",
                { host: targetHost?.name ?? req.host_id },
              )
            : message("原连接请求已结束，不会继续执行", "The original connection request has ended and will not run."),
          "warn",
        );
      } else if (decision === "reject") {
        pushToast(
          message("已拒绝「{host}」的本次连接请求", "Rejected connection request for \"{host}\"", {
            host: targetHost?.name ?? req.host_id,
          }),
          "warn",
        );
      } else {
        pushToast(
          decision === "connect_and_enable"
            ? message(
                "已允许连接并为「{host}」开启按需自动连接，原 AI 请求将继续",
                "Allowed connection and enabled on-demand auto-connect for \"{host}\". The AI request will continue.",
                { host: targetHost?.name ?? req.host_id },
              )
            : message(
                "已允许本次连接「{host}」，原 AI 请求将继续",
                "Allowed one-time connection to \"{host}\". The AI request will continue.",
                { host: targetHost?.name ?? req.host_id },
              ),
        );
      }
    } catch (err) {
      setErrById((prev) => ({ ...prev, [req.request_id]: errorText(err) }));
    } finally {
      setPending(null);
    }
  };

  return (
    <RequestGroup
      count={requests.length}
      hasError={requests.some((req) => Boolean(errById[req.request_id]))}
      label={t("AI 按需连接请求", "AI on-demand connection requests")}
    >
      {requests.map((req) => {
        const host = hostMap.get(req.host_id);
        const reviewProxy = host?.proxy_version && !host.proxy_trusted;
        const jump = host?.jump_host_id ? hostMap.get(host.jump_host_id) : undefined;
        const decision = pending?.id === req.request_id ? pending.decision : null;
        const itemErr = errById[req.request_id];
        return (
          <div
            key={req.request_id}
            className="global-alert warn"
            role="group"
            aria-label={host?.name ?? req.host_id}
            style={{ flexWrap: "wrap", rowGap: "var(--space-6)" }}
          >
            <Icon name="connect" className="sm" />
            <span className="global-alert-text" role={requests.length === 1 ? "alert" : undefined} style={{ minWidth: "220px" }}>
              <strong><AICaller caller={req.caller} /></strong>{" "}
              {t("请求连接 ", "requested to connect to ")}
              <strong>
                {host?.proxy_version ? "ProxyCommand → " : jump ? `${jump.name} → ` : ""}
                {host?.name ?? req.host_id}
              </strong>
              {host?.production && <strong className="request-production">{t("生产主机", "Production")}</strong>}
              {isEn
                ? ` (${connectRequestMethodLabel(req.method)})`
                : `（${connectRequestMethodLabel(req.method)}）`}
              {host && <strong> · AI {hostPolicyLabel(host, locale)}</strong>}
              <RequestCountdown expiresAt={req.expires_at} />
              <span className="muted" style={{ marginLeft: "var(--space-6)", fontSize: "var(--text-small)" }}>
                {reviewProxy ? t("请先核对本机代理。保存新配置会取消本次请求，需重新申请。", "Review the local proxy first. Saving a new configuration cancels this request; request a new connection.") : t(
                  "本次授权仅建立 SSH 连接，后续命令仍按主机审批策略执行",
                  "Grants SSH connection only; subsequent commands still follow the host approval policy.",
                )}
              </span>
            </span>
            {req.state === "pending" ? (
              <Toolbar layout="inline" style={{ marginLeft: "auto" }}>
                {reviewProxy && host ? (
                  <Button variant="primary" size="sm" disabled={decision !== null}
                    onClick={() => openEditHost(host)}>
                    {t("核对代理", "Review proxy")}
                  </Button>
                ) : <>
                <Button
                  variant="primary" size="sm"
                  loading={decision === "connect_once"} disabled={pending !== null}
                  onClick={() => void respond(req, "connect_once")}
                >
                  {decision === "connect_once" ? t("处理中…", "Working…") : t("仅本次连接", "Connect once")}
                </Button>
                <Button
                  size="sm"
                  loading={decision === "connect_and_enable"} disabled={pending !== null}
                  onClick={() => void respond(req, "connect_and_enable")}
                >
                  {t("连接并开启按需连接", "Connect & enable auto-connect")}
                </Button>
                </>}
                <Button
                  variant="danger" size="sm"
                  loading={decision === "reject"} disabled={pending !== null}
                  onClick={() => void respond(req, "reject")}
                >
                  {t("拒绝", "Reject")}
                </Button>
              </Toolbar>
            ) : (
              <span className="muted" style={{ marginLeft: "auto", fontSize: "var(--text-small)" }}>
                {t("正在建立连接并接续原请求…", "Connecting and resuming the original request…")}
              </span>
            )}
            {itemErr && (
              <div role="alert" className="msg-error" style={{ width: "100%", margin: "var(--space-2) 0 0" }}>
                {itemErr}
              </div>
            )}
          </div>
        );
      })}
    </RequestGroup>
  );
}
