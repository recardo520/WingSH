import { IconButton } from "../../shared/ui/Controls";
import { jobName } from "../../api";
import { AICaller } from "./AICaller";
import { translateBackendText, useI18n, message } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { EnvironmentList } from "./ScriptCode";

import type { LoadedJobDetail } from "./useJobDetail";
import { fullDateTime } from "./jobDetailPresentation";
export function JobInfoPanel({ model }: {
  model: Pick<LoadedJobDetail,
    "hostLabel"
    | "copyText"
    | "tab"
    | "shownEnv"
    | "detail"
    | "currentJob"
    | "toggleEnv"
    | "frozenTarget"
  >;
}) {
  const { t, locale } = useI18n();
  const {
    hostLabel,
    copyText,
    tab,
    shownEnv,
    detail,
    currentJob,
    toggleEnv,
    frozenTarget,
  } = model;
  return (
    <>
      {/* Info Tab */}
      <div
        id="panel-info"
        role="tabpanel"
        aria-labelledby="tab-info"
        hidden={tab !== "info"}
        style={{
          flex: 1,
          minHeight: 0,
          overflowY: "auto",
          padding: "var(--space-16) var(--space-20)",
          display: tab === "info" ? "flex" : "none",
          flexDirection: "column",
          gap: "var(--space-16)",
        }}
      >
        {tab === "info" && (
          <>
        <dl className="kv-grid">
          <div>
            <dt>{t("任务名称", "Job name")}</dt>
            <dd>{jobName(detail.job)}</dd>
          </div>
          <div>
            <dt>{t("主机", "Host")}</dt>
            <dd>{hostLabel}</dd>
          </div>
          <div>
            <dt>{t("调用方", "Caller")}</dt>
            <dd><AICaller caller={detail.job.caller} /></dd>
          </div>
          <div>
            <dt>{t("提交时间", "Submitted")}</dt>
            <dd>{fullDateTime(detail.job.created_at)}</dd>
          </div>
          <div>
            <dt>{t("原执行目标", "Original target")}</dt>
            <dd>
              <code className="mono">{frozenTarget}</code>
            </dd>
          </div>
          <div>
            <dt>{t("执行目录", "Working dir")}</dt>
            <dd>
              <code className="mono">
                {detail.execution.cwd || t("已从历史恢复", "Restored from history")}
              </code>
            </dd>
          </div>
          <div>
            <dt>{t("解释器", "Interpreter")}</dt>
            <dd>
              <code className="mono">
                {detail.execution.interpreter || t("审计记录", "Audit record")}
              </code>
            </dd>
          </div>
          <div>
            <dt>{t("运行期限", "Timeout")}</dt>
            <dd>
              {detail.execution.run_timeout_ms
                ? `${detail.execution.run_timeout_ms / 1000}s`
                : "—"}{" "}
              {t("· 停止结果按执行证据核验", "· Stop status verified by execution evidence")}
            </dd>
          </div>
          {detail.job.approval_grant_id && (
            <div>
              <dt>{t("临时授权", "Temporary grant")}</dt>
              <dd>
                {t("限时免确认", "Auto-approve window")}
                {detail.job.grant_expires_at
                  ? t(" · 截止 {time}", " · Expires {time}", {
                      time: fullDateTime(detail.job.grant_expires_at),
                    })
                  : ""}
              </dd>
            </div>
          )}
          {currentJob?.resolved_manually && (
            <div>
              <dt>{t("人工确认", "Manual verification")}</dt>
              <dd>
                {t("已人工确认（保留原状态）", "Manually verified (original state kept)")}
                {currentJob.resolution_note
                  ? ` · ${currentJob.resolution_note}`
                  : ""}
                {currentJob.resolved_at
                  ? ` · ${fullDateTime(currentJob.resolved_at)}`
                  : ""}
              </dd>
            </div>
          )}
        </dl>

        <div className="inset-group">
          <div className="inset-block">
            <span className="insp-label">
              {t("环境变量（默认遮盖）", "Environment variables (masked by default)")}
            </span>
            <EnvironmentList
              env={detail.execution.env}
              overrides={detail.job.env_overrides}
              shown={shownEnv}
              toggle={toggleEnv}
            />
          </div>

          {currentJob?.exec_evidence && (
            <div
              className="inset-block"
              aria-label={t("执行与清理证据", "Execution & cleanup evidence")}
            >
              <span className="insp-label">
                {t("执行与清理证据", "Execution & cleanup evidence")}
              </span>
              <dl className="kv-grid">
                <div>
                  <dt>{t("执行托管", "Supervisor")}</dt>
                  <dd>
                    {currentJob.exec_evidence.supervisor === "systemd"
                      ? t("系统服务隔离 (systemd)", "Systemd scope")
                      : t("SSH 直接执行", "Direct SSH")}
                  </dd>
                </div>
                <div>
                  <dt>{t("停止请求", "Stop requested")}</dt>
                  <dd>
                    {currentJob.exec_evidence.stop_requested
                      ? t("已请求", "Yes")
                      : t("未请求", "No")}
                  </dd>
                </div>
                <div>
                  <dt>{t("停止结果", "Stop result")}</dt>
                  <dd>
                    {currentJob.exec_evidence.stop_succeeded == null
                      ? t("未知", "Unknown")
                      : currentJob.exec_evidence.stop_succeeded
                        ? t("成功", "Succeeded")
                        : t("失败", "Failed")}
                  </dd>
                </div>
                <div>
                  <dt>{t("进程树清理", "Process tree")}</dt>
                  <dd>
                    {currentJob.exec_evidence.process_tree_cleared == null
                      ? t("未知", "Unknown")
                      : currentJob.exec_evidence.process_tree_cleared
                        ? t("已确认", "Cleared")
                        : t("仍有进程", "Processes remain")}
                  </dd>
                </div>
                <div>
                  <dt>{t("命令退出码", "Exit code")}</dt>
                  <dd>{currentJob.exec_evidence.command_exit_code ?? t("未知", "Unknown")}</dd>
                </div>
              </dl>
              {currentJob.exec_evidence.message && (
                <p className="footnote">
                  {translateBackendText(currentJob.exec_evidence.message, locale)}
                </p>
              )}
            </div>
          )}
          {currentJob?.file_evidence && (
            <p className="footnote" aria-label={t("文件提交证据", "File apply evidence")}>
              {t("文件提交：", "File apply: ")}
              {currentJob.file_evidence.state === "applied"
                ? t("已确认", "Applied")
                : currentJob.file_evidence.state === "not_applied"
                  ? t("未提交", "Not applied")
                  : t("结果未知，请人工核验哈希", "Unknown — verify SHA-256 manually")}{" "}
              {currentJob.file_evidence.message
                ? translateBackendText(currentJob.file_evidence.message, locale)
                : ""}
            </p>
          )}

        </div>

        <details className="disclosure" style={{ margin: 0 }}>
          <summary>
            <span>{t("技术与审计标识", "Technical & audit identifiers")}</span>
            <Icon name="chevron" className="sm" />
          </summary>
          <div className="disclosure-body">
            <dl className="kv-grid">
              <div>
                <dt>{t("任务 ID", "Job ID")}</dt>
                <dd style={{ display: "flex", gap: "var(--space-6)", alignItems: "center" }}>
                  <code className="mono">{detail.job.job_id}</code>
                  <IconButton
                    aria-label={t("复制任务 ID", "Copy job ID")}
                    onClick={() =>
                      void copyText(
                        detail.job.job_id,
                        message("已复制任务 ID", "Job ID copied"),
                      )
                    }
                  >
                    <Icon name="copy" className="sm" />
                  </IconButton>
                </dd>
              </div>
              {detail.job.idempotency_key && (
                <div>
                  <dt>{t("防重复编号", "Idempotency key")}</dt>
                  <dd>
                    <code className="mono" style={{ overflowWrap: "anywhere" }}>
                      {detail.job.idempotency_key}
                    </code>
                  </dd>
                </div>
              )}
              {detail.job.approval_grant_id && (
                <div>
                  <dt>{t("临时授权 ID", "Approval grant ID")}</dt>
                  <dd>
                    <code className="mono">{detail.job.approval_grant_id}</code>
                  </dd>
                </div>
              )}
              {detail.job.execution_digest && (
                <div style={{ gridColumn: "1 / -1" }}>
                  <dt>{t("执行摘要", "Execution digest")}</dt>
                  <dd>
                    <code
                      className="mono"
                      style={{
                        fontSize: "var(--text-small)",
                        color: "var(--ink-2)",
                        overflowWrap: "anywhere",
                      }}
                    >
                      {detail.job.execution_digest}
                    </code>
                  </dd>
                </div>
              )}
            </dl>
          </div>
        </details>
          </>
        )}
      </div>

    </>
  );
}
