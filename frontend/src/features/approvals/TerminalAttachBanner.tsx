import { Toolbar } from "../../shared/patterns";
import { Button } from "../../shared/ui/Controls";
import { RequestCountdown, RequestGroup } from "./RequestGroup";
import { useState } from "react";
import {
  desktopCall,
  errorText,
  type TerminalAttachRequestItem,
} from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { AICaller } from "../jobs";
import { useI18n, message } from "../../shared/i18n";
import {
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
} from "../../app/state/coreStore";
import { useSessionsStore } from "../../app/state/tabsStore";

type Decision = "allow" | "reject";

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

  const requests = (pendingTerminalRequests ?? []).filter(
    (r) => r.state === "pending" && r.operation !== "open",
  );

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
    <RequestGroup
      count={requests.length}
      hasError={requests.some((req) => Boolean(errById[req.request_id]))}
      label={t("AI 终端接管请求", "AI terminal takeover requests")}
    >
      {requests.map((req) => {
        const host = hostMap.get(req.host_id);
        const hostName = host?.name ?? req.host_id;
        const num = req.terminal_number || getTerminalNumber(req.terminal_id);
        const decision = pending?.id === req.request_id ? pending.decision : null;
        const itemErr = errById[req.request_id];

        return (
          <div
            key={req.request_id}
            className="global-alert warn request-row"
            role="group"
            aria-label={t("{host} 终端 #{num}", "{host} terminal #{num}", { host: hostName, num })}
          >
            <Icon name="terminal" className="sm" />
            <span className="global-alert-text" role={requests.length === 1 ? "alert" : undefined}>
              <strong><AICaller caller={req.caller} /></strong> {req.operation === "open" ? t("请求创建并控制 ", "requested creation and control of ") : t("请求接管 ", "requested control of ")}
              <strong>
                {t("{host} 终端 #{num}", "{host} terminal #{num}", { host: hostName, num })}
              </strong>
              {host?.production && (
                <strong className="request-production">
                  {t("生产主机", "Production")}
                </strong>
              )}
              <RequestCountdown expiresAt={req.expires_at} />
              <span className="request-note">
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
                {decision === "allow" ? t("处理中…", "Working…") : req.operation === "open" ? t("允许创建与控制", "Allow creation and control") : t("允许接管", "Allow takeover")}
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
