import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { formatAICaller, jobName, type Job, type WorkspaceAccessRequest } from "../../api";
import type { core_SecretPrompt } from "../../api/desktopContract";
import { useI18n } from "../../shared/i18n";
import { useApprovalHistory } from "./stores/approvalHistory";
import { useCoreDataStore } from "./stores/coreDataStore";

export type Approval = {
  key: string;
  title: string;
  subtitle: string;
  hostId?: string;
  expiresAt?: string;
} & (
  | { kind: "kube"; request: import("../../api/desktopContract").protocol_KubeReview }
  | { kind: "job"; request: Job }
  | { kind: "workspace"; request: WorkspaceAccessRequest }
  | { kind: "secret"; request: core_SecretPrompt }
  | { kind: "terminal"; request: import("../../api").TerminalAttachRequestItem }
);

const Queue = createContext<Approval[]>([]);
export function useApprovalQueue() {
  return useContext(Queue);
}

// One list drives the drawer, badges, search and arrival notifications.
// The queue holds snapshot metadata only, never the user's secret inputs.
export function ApprovalQueueProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const jobs = useCoreDataStore((s) => s.snapshot?.pending_approvals);
  const kube = useCoreDataStore(s => s.snapshot?.pending_kube);
  const terminals = useCoreDataStore(s => s.snapshot?.pending_terminal_requests);
  const access = useCoreDataStore((s) => s.snapshot?.pending_workspace_requests);
  const secrets = useCoreDataStore((s) => s.snapshot?.project_secrets);
  const hosts = useCoreDataStore((s) => s.hostMap);
  const history = useApprovalHistory();
  const [expiryTick, setExpiryTick] = useState(0);

  const pending = useMemo<Approval[]>(() => {
    const list: Approval[] = [];
    const now = Date.now();
    for (const r of terminals ?? []) {
      if (r.operation !== "open" || r.state !== "pending" || !(Date.parse(r.expires_at) > now)) continue;
      list.push({ kind: "terminal", request: r, key: "terminal:" + r.request_id, hostId: r.host_id, expiresAt: r.expires_at,
        title: t("创建并控制终端", "Create and control terminal"), subtitle: hosts.get(r.host_id)?.name ?? r.host_id });
    }
    for (const r of kube ?? []) {
      if (Date.parse(r.expires_at) <= now) continue;
      list.push({kind: "kube", request: r, key: "kube:" + r.id, expiresAt: r.expires_at,
        title: "Kubernetes · " + (r.action ?? r.query.resource), subtitle: r.context + " / " + r.query.namespace});
    }
    for (const r of access ?? []) {
      if (!(Date.parse(r.expires_at) > now)) continue;
      list.push({
        kind: "workspace",
        key: "workspace:" + r.id,
        request: r,
        expiresAt: r.expires_at,
        title: t("会话授权", "Session access"),
        subtitle: formatAICaller(r.caller) + " · " + r.session_id,
      });
    }
    for (const r of secrets?.locked ? [] : (secrets?.requests ?? [])) {
      list.push({
        kind: "secret",
        key: "secret:" + r.id,
        request: r,
        hostId: r.host,
        title: r.host ? t("机密写入", "Secret writes") : t("创建机密", "Create secrets"),
        subtitle: r.host ? (hosts.get(r.host)?.name ?? r.host) + " · " + r.environment : r.environment,
      });
    }
    for (const j of jobs ?? []) {
      const deadline = Date.parse(j.approval_expires_at);
      // Desktop jobs without a deadline can carry the Go zero timestamp.
      if (deadline > 0 && deadline <= now) continue;
      list.push({
        kind: "job",
        key: "job:" + j.job_id,
        request: j,
        hostId: j.host_id,
        expiresAt: deadline > 0 ? j.approval_expires_at : undefined,
        title: jobName(j),
        subtitle: hosts.get(j.host_id)?.name ?? j.host_id,
      });
    }
    // A successful decision must not reappear if the next snapshot fails.
    const handled = new Set(history.map((row) => row.key));
    return list.filter((item) => !handled.has(item.key));
  }, [access, kube, terminals, secrets, jobs, hosts, t, expiryTick, history]);

  useEffect(() => {
    if (secrets?.locked)
      useApprovalHistory.setState((rows) => rows.filter((r) => r.category !== "secret"), true);
  }, [secrets?.locked]);

  // Requests can expire without a desktop event, even with the drawer closed.
  useEffect(() => {
    let next = Infinity;
    for (const item of pending) {
      if (item.expiresAt) next = Math.min(next, Date.parse(item.expiresAt));
    }
    if (!Number.isFinite(next)) return;
    const timer = window.setTimeout(
      () => setExpiryTick((n) => n + 1),
      Math.min(2147483647, Math.max(0, next - Date.now())),
    );
    return () => window.clearTimeout(timer);
  }, [pending]);

  return <Queue.Provider value={pending}>{children}</Queue.Provider>;
}
