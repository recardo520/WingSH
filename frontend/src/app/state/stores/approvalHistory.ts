import { create } from "zustand";
import { jobName, type Host, type Job } from "../../../api";

// Session-only receipts, not an audit log. Never retain a decision payload,
// file contents, execution details or a credential in the inbox.
export type ApprovalSummary = {
  key: string;
  caller: string;
  category: "kube" | "workspace" | "secret" | "file" | "command" | "terminal";
  project?: string;
  session?: string;
  directory?: string;
  environment?: string;
  count?: number;
  host?: string;
  production?: boolean;
  jobTitle?: string;
  path?: string;
};
export type Outcome = "allow" | "reject" | "save";
export type Receipt = ApprovalSummary & { outcome: Outcome; at: number };

export const useApprovalHistory = create<Receipt[]>(() => []);

export function recordApproval(summary: ApprovalSummary, outcome: Outcome) {
  const receipt = { ...summary, outcome, at: Date.now() };
  useApprovalHistory.setState(
    (rows) => [receipt, ...rows.filter((r) => r.key !== receipt.key)].slice(0, 100),
    true,
  );
}

export function jobSummary(job: Job, host?: Host): ApprovalSummary {
  return {
    key: "job:" + job.job_id,
    caller: job.caller,
    category: job.file_apply ? "file" : "command",
    host: host?.name ?? job.host_id,
    production: host?.production,
    jobTitle: jobName(job),
    path: job.file_apply?.path,
  };
}
