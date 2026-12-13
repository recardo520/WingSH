import { inspectionKindLabel, terminal as isTerminalState, type Detail, type Job } from "../../api";
import { formatDateLocale, tr } from "../../shared/i18n";

export const fullDateTime = (date: string) =>
  new Date(date).toLocaleString(formatDateLocale(), { hour12: false });

function scriptFirstLine(script: string) {
  if (!script) return "";
  const lines = script
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);
  return lines.find((l) => !l.startsWith("#")) ?? lines[0] ?? "";
}

export function describeOutputStrip(detail: Detail | null): {
  label: string;
  text: string;
  action: string;
} | null {
  if (!detail) return null;
  const fileApply = detail.job.file_apply;
  if (fileApply) {
    if (fileApply.upload_id) return null;
    const verb = fileApply.delete
        ? tr("删除", "Delete")
        : !fileApply.before_sha256
          ? tr("新建", "Create")
          : tr("修改", "Edit");
    return {
      label: tr("文件", "File"),
      text: `${verb} ${fileApply.path}`,
      action: tr("查看变更", "View changes"),
    };
  }
  const inspect = detail.job.inspection;
  if (inspect) {
    const kindLabel = inspect.kind ? inspectionKindLabel(inspect.kind) : inspect.kind;
    const parts = [kindLabel];
    if (inspect.unit) parts.push(inspect.unit);
    if (inspect.limit) parts.push(tr("最近 {limit} 条", "Last {limit}", { limit: inspect.limit }));
    return {
      label: tr("巡检", "Inspect"),
      text: parts.join(" · "),
      action: tr("查看参数", "View params"),
    };
  }
  const line = scriptFirstLine(detail.script);
  if (!line) return null;
  return {
    label: tr("命令", "Command"),
    text: line,
    action: tr("查看脚本", "View script"),
  };
}

export function isUnresolvedJob(j: Job) {
  return (
    !isTerminalState(j.state) ||
    (j.state === "unknown" && !j.resolved_manually)
  );
}

export function canResolveManually(j: Job) {
  return isTerminalState(j.state) && isUnresolvedJob(j);
}

export function canChangeHistory(j: Job) {
  return !isUnresolvedJob(j);
}

export function uploadPhaseLabel(phase?: string): string {
  switch (phase) {
    case "checking_target": return tr("检查目标文件", "Checking target");
    case "uploading": return tr("上传中", "Uploading");
    case "verifying": return tr("校验文件", "Verifying file");
    case "committing": return tr("提交文件", "Committing file");
    case "verifying_commit": return tr("核实提交结果", "Verifying commit");
    case "completed": return tr("上传完成", "Upload complete");
    default: return tr("等待上传", "Waiting to upload");
  }
}
