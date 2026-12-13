import type { OutputLogStatus } from "../../api";
import { tr, useI18n } from "../../shared/i18n";

const reasonsZh: Record<string, string> = {
  queue_full: "日志写入队列已满",
  record_limit: "达到单条记录保存上限",
  storage_error: "日志存储写入失败",
  sequence_gap: "收到的输出序列不连续",
  app_interrupted: "应用异常退出，末尾可能未保存",
  remote_output_incomplete: "未取得完整的远端输出证据",
  checkpoint_limit: "屏幕关键帧超出保存上限",
  retention_policy: "已按保留期限或容量规则清理",
};

const reasonsEn: Record<string, string> = {
  queue_full: "Log write queue is full",
  record_limit: "Per-record storage limit reached",
  storage_error: "Failed to write to log storage",
  sequence_gap: "Output sequence gap detected",
  app_interrupted: "App exited unexpectedly; trailing output may be missing",
  remote_output_incomplete: "Incomplete remote output evidence",
  checkpoint_limit: "Screen checkpoint limit exceeded",
  retention_policy: "Pruned by retention policy",
};

export function outputLogReasonText(reason?: string): string {
  const key = reason ?? "";
  return tr(
    reasonsZh[key] ?? "记录不完整",
    reasonsEn[key] ?? "Incomplete record",
  );
}

export function OutputLogNotice({
  log,
  preparing,
  inline,
}: {
  log: OutputLogStatus;
  preparing?: boolean;
  inline?: boolean;
}) {
  const { t } = useI18n();
  let text: string;
  switch (log.state) {
    case "recording":
      text = t("输出保存中", "Saving output");
      break;
    case "complete":
      text = t("输出已完整保存 · {kib} KiB", "Output saved · {kib} KiB", {
        kib: (log.saved_bytes / 1024).toFixed(1),
      });
      break;
    case "partial":
      text = t(
        "输出部分缺失 · {reason}{suffix}",
        "Partial output · {reason}{suffix}",
        {
          reason: outputLogReasonText(log.reason),
          suffix: log.missing_from
            ? t(" · 后续部分未确认保存", " · subsequent output unconfirmed")
            : "",
        },
      );
      break;
    case "pruned":
      text = t(
        "输出已按保留规则清理，历史记录仍保留。",
        "Output pruned by retention policy; history summary is preserved.",
      );
      break;
    case "unretained":
      text = t(
        "此任务没有可回放的持久化输出。",
        "No persisted output is available for this task.",
      );
      break;
    default:
      text = t(
        "无法识别输出保存状态，请刷新后重试。",
        "The output storage status is unrecognized. Refresh to check it.",
      );
      break;
  }

  const tone =
    log.state === "partial"
      ? "warn"
      : log.state === "recording"
        ? "recording"
        : log.state === "pruned" || log.state === "unretained"
          ? "muted-state"
          : "";

  return (
    <div
      className={`output-log-notice ${tone} ${inline ? "inline" : ""}`}
      role="status"
    >
      <span className="output-log-notice-text">{text}</span>
      {log.pending && log.state !== "recording" && (
        <span className="output-log-notice-sub">
          {t("正在保存已接收的输出…", "Saving received output…")}
        </span>
      )}
      {preparing && (
        <span className="output-log-notice-sub">
          {t("正在准备历史脱敏输出…", "Preparing redacted history output…")}
        </span>
      )}
    </div>
  );
}
