import { formatAICaller, labels, terminationLabel, type Job } from "../../api";
import { tr, translateBackendText } from "../../shared/i18n";

export function jobFeedSummary(job: Job): string {
  const caller = formatAICaller(job.caller);
  if (job.state === "pending_approval") {
    return tr("{caller} 申请执行 · 等待人工审批", "{caller} requested run · Pending approval", {
      caller,
    });
  }
  if (job.state === "unknown") {
    return (
      (job.error?.message ? translateBackendText(job.error.message) : "") ||
      tr("远端状态未知 · 请核实后确认", "Remote state unknown · Verify and confirm")
    );
  }
  if (job.error?.message) {
    return `${labels[job.state] ?? job.state} · ${translateBackendText(job.error.message)}`;
  }
  if (job.remote_exit_code != null) {
    return `${labels[job.state] ?? job.state} · exit ${job.remote_exit_code} · ${caller}`;
  }
  if (job.termination_reason) {
    return `${labels[job.state] ?? job.state} · ${terminationLabel(job.termination_reason)}`;
  }
  return `${labels[job.state] ?? job.state} · ${caller}`;
}
