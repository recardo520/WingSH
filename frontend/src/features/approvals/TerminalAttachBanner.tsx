import { Toolbar } from "../../shared/patterns";
import { Button } from "../../shared/ui/Controls";
import { useEffect, useState } from "react";
import {
  desktopCall,
  errorText,
  type TerminalAttachRequestItem,
} from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { AICaller } from "../jobs";
import { tr, useI18n, message } from "../../shared/i18n";
import {
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
} from "../../app/state/coreStore";
import { useSessionsStore } from "../../app/state/tabsStore";

type Decision = "allow" | "reject";

function formatLeft(expiresAt: string, nowMs: number) {
  const target = Date.parse(expiresAt);
  if (Number.isNaN(target) || target <= 0) return "";
  const sec = Math.max(0, Math.ceil((target - nowMs) / 1000));
  if (sec <= 0) return tr("即将超时", "Expiring");
  return `${sec}s`;
}

export function TerminalAttachBanner() {
  const { t } = useI18n();
  const pendingTerminalRequests = useCoreDataStore(
    (s) => s.snapshot?.pending_terminal_requests,
  );
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const { refresh } = useCoreActions();
  const terminals = useCoreDataStore((s) => s.terminals);
  const focusTerminal = useSessionsStore((s) => s.focusTerminal);
  const getTerminalNumber = (terminalId: string) =>
    terminals.find((t) => t.id === terminalId)?.number ?? 0;
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const [pending, setPending] = useState<{ id: string; decision: Decision } | null>(null);
  const [errById, setErrById] = useState<Record<string, string>>({});
  const [nowMs, setNowMs] = useState(() => Date.now());

  const requests = (pendingTerminalRequests ?? []).filter(
    (r) => r.state === "pending",
  );

  useEffect(() => {
    if (!requests.length) return;
    setNowMs(Date.now());
    const t = setInterval(() => setNowMs(Date.now()), 1000);
    return () => clearInterval(t);
  }, [requests.length]);

  if (!requests.length) return null;

  const respond = async (
    req: TerminalAttachRequestItem,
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
        "RespondTerminalRequest",
        req.request_id,
        decision,
      );
      await refresh();
      const hostName = hostMap.get(req.host_id)?.name ?? req.host_id;
      const num = req.terminal_number || getTerminalNumber(req.terminal_id);
      const state = result.request?.state;
      if (state === "cancelled" || state === "expired") {
        pushToast(message("原终端接管请求已结束，未授予权限", "The original takeover request has ended; no permission granted."), "warn");
      } else if (decision === "reject") {
        pushToast(
          message("已拒绝「{host}」终端 #{num} 的接管请求", "Rejected takeover request for \"{host}\" terminal #{num}", {
            host: hostName,
            num,
          }),
          "warn",
        );
      }
    } catch (err) {
      setErrById((prev) => ({ ...prev, [req.request_id]: errorText(err) }));
    } finally {
      setPending(null);
    }
  };

  return (
    <div className="global-alerts" aria-label={t("AI 终端接管请求", "AI terminal takeover requests")}>
      {requests.map((req) => {
        const host = hostMap.get(req.host_id);
        const hostName = host?.name ?? req.host_id;
        const num = req.terminal_number || getTerminalNumber(req.terminal_id);
        const left = formatLeft(req.expires_at, nowMs);
        const decision = pending?.id === req.request_id ? pending.decision : null;
        const itemErr = errById[req.request_id];

        return (
          <div
            key={req.request_id}
            className="global-alert warn"
            role="alert"
            style={{ flexWrap: "wrap", rowGap: "var(--space-6)" }}
          >
            <Icon name="terminal" className="sm" />
            <span className="global-alert-text" style={{ minWidth: "220px" }}>
              <strong><AICaller caller={req.caller} /></strong> {t("请求接管 ", "requested control of ")}
              <strong>
                {t("{host} 终端 #{num}", "{host} terminal #{num}", { host: hostName, num })}
              </strong>
              {host?.production && (
                <span style={{ color: "var(--danger)", marginLeft: "var(--space-6)", fontWeight: "var(--weight-strong)" }}>
                  {t("生产主机", "Production")}
                </span>
              )}
              {left ? t(" · 剩余 {left}", " · {left} left", { left }) : ""}
              <span className="muted" style={{ marginLeft: "var(--space-6)", fontSize: "var(--text-small)" }}>
                {t(
                  "仅限当前终端，随时可点「我来处理」或「收回并锁定」",
                  "Applies only to this terminal. Click \"Take over\" or \"Reclaim & lock\" anytime.",
                )}
              </span>
            </span>
            <Toolbar layout="inline" style={{ marginLeft: "auto" }}>
              <Button
                size="sm"
                disabled={decision !== null}
                onClick={() => focusTerminal(req.terminal_id)}
              >
                {t("查看终端", "View terminal")}
              </Button>
              <Button variant="primary" size="sm" loading={decision === "allow"} disabled={pending !== null}
                onClick={() => void respond(req, "allow")}>
                {decision === "allow" ? t("处理中…", "Working…") : t("允许接管", "Allow takeover")}
              </Button>
              <Button
                variant="danger" size="sm"
                loading={decision === "reject"} disabled={pending !== null}
                onClick={() => void respond(req, "reject")}
              >
                {t("拒绝", "Reject")}
              </Button>
            </Toolbar>
            {itemErr && (
              <div className="msg-error" style={{ width: "100%", margin: "var(--space-2) 0 0" }}>
                {itemErr}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
