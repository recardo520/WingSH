import { useEffect, useState } from "react";
import { desktopCall, errorText, formatAICaller, type WorkspaceAccessRequest } from "../api";
import { useCoreActions, useCoreDataStore } from "../app/state/coreStore";
import { translateBackendText, useI18n } from "../shared/i18n";
import { Icon } from "../shared/ui/Icon";

export function WorkspaceAccessBanner() {
  const { t, locale } = useI18n();
  const requests = useCoreDataStore((s) => s.snapshot?.pending_workspace_requests);
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const { refresh } = useCoreActions();
  const [selected, setSelected] = useState<Record<string, string>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState("");
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!requests?.length) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [requests?.length]);

  const respond = async (request: WorkspaceAccessRequest, workspace: string, allow: boolean) => {
    if (busy) return;
    setBusy(request.id);
    setErrors((prev) => ({ ...prev, [request.id]: "" }));
    try {
      await desktopCall("RespondWorkspaceAccess", request.id, workspace, allow);
      await refresh();
    } catch (err) {
      setErrors((prev) => ({ ...prev, [request.id]: errorText(err) }));
    } finally {
      setBusy("");
    }
  };

  const pending = (requests ?? []).filter((r) => Date.parse(r.expires_at) > now);
  if (!pending.length) return null;
  return (
    <div className="global-alerts workspace-requests" aria-label={t("AI 项目访问授权", "AI workspace access")}>
      {pending.map((request) => {
        const workspace = selected[request.id] ?? request.suggested_workspace_id ?? "";
        const target = workspaces?.find((w) => w.id === workspace);
        return (
          <div key={request.id} className="global-alert warn workspace-request" role="alert">
            <Icon name="shield" className="sm" />
            <div className="global-alert-text">
              <strong>{formatAICaller(request.caller)}</strong>{" "}
              {t("请求项目访问权限", "requests workspace access")}
              <span className="muted"> · {request.session_id}</span>
              {request.directory.length > 60 ? (
                <details className="workspace-directory">
                  <summary title={request.directory}>
                    <span className="mono">{request.directory.slice(0, 20)}…{request.directory.slice(-28)}</span>
                    <span className="workspace-expand">{t("完整路径", "Full path")}</span>
                  </summary>
                  <div className="mono">{request.directory}</div>
                </details>
              ) : <div className="mono">{request.directory}</div>}
              <span className="muted">
                {t("授权后此会话仅能操作所选项目的主机，项目内沿用现有自动执行策略。", "This session can access only the selected workspace's hosts. Existing automatic execution policies still apply.")}
              </span>
            </div>
            <div className="inline-actions">
              <label htmlFor={`workspace-access-${request.id}`}>{t("授权项目", "Workspace")}</label>
              <select className="native-input" id={`workspace-access-${request.id}`} value={target ? workspace : ""} disabled={!!busy} onChange={(e) => setSelected((prev) => ({ ...prev, [request.id]: e.target.value }))}>
                <option value="">{t("选择项目", "Select workspace")}</option>
                {(workspaces ?? []).map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
              </select>
              <button type="button" className="btn sm primary" disabled={!!busy || !target} onClick={() => void respond(request, workspace, true)}>
                {busy === request.id ? t("处理中…", "Working…") : t("授权此项目", "Allow workspace")}
              </button>
              <button type="button" className="btn sm danger" disabled={!!busy} onClick={() => void respond(request, "", false)}>{t("拒绝", "Reject")}</button>
            </div>
            {errors[request.id] && <p className="msg-error" style={{ width: "100%" }}>{translateBackendText(errors[request.id], locale)}</p>}
          </div>
        );
      })}
    </div>
  );
}
