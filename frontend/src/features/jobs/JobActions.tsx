import {
  desktopCall,
  isMac,
  labels,
  terminal as isTerminalState,
} from "../../api";
import { useI18n } from "../../shared/i18n";

import type { LoadedJobDetail } from "./useJobDetail";
export function JobActions({ model }: {
  model: Pick<LoadedJobDetail,
    "jobID"
    | "action"
    | "tab"
    | "setTab"
    | "outputTruncated"
    | "setReviewedScripts"
    | "resolveOpen"
    | "setResolveOpen"
    | "resolveNote"
    | "setResolveNote"
    | "confirmPurge"
    | "setConfirmPurge"
    | "historyBusy"
    | "historyError"
    | "detail"
    | "currentJob"
    | "pendingApproval"
    | "requiresExplicitReview"
    | "canApproveDirectly"
    | "approve"
    | "mutateHistory"
    | "resolveManually"
    | "jobBusy"
    | "historyMutable"
    | "manuallyResolvable"
  >;
}) {
  const { t } = useI18n();
  const {
    jobID,
    action,
    tab,
    setTab,
    outputTruncated,
    setReviewedScripts,
    resolveOpen,
    setResolveOpen,
    resolveNote,
    setResolveNote,
    confirmPurge,
    setConfirmPurge,
    historyBusy,
    historyError,
    detail,
    currentJob,
    pendingApproval,
    requiresExplicitReview,
    canApproveDirectly,
    approve,
    mutateHistory,
    resolveManually,
    jobBusy,
    historyMutable,
    manuallyResolvable,
  } = model;
  return (
    <>
      {historyError && (
        <div className="global-alert error" role="alert">
          <span className="global-alert-text">{historyError}</span>
        </div>
      )}

      {resolveOpen && currentJob && manuallyResolvable && (
        <div className="task-inline-confirm" role="alert">
          <div style={{ marginBottom: "6px" }}>
            <strong>{t("填写核实说明（可选）", "Verification note (optional)")}</strong>
            {t(
              "：确认后按当前状态「{state}」记录说明，并解锁归档或删除主机。",
              ": Records the note under state \"{state}\" and unlocks archiving or host deletion.",
              { state: labels[currentJob.state] ?? currentJob.state },
            )}
          </div>
          <input
            className="native-input"
            style={{ marginBottom: "8px" }}
            placeholder={t(
              "填写核实说明（例如：已确认远端无残留进程）",
              "Add verification note (e.g. confirmed no leftover remote process)",
            )}
            value={resolveNote}
            disabled={jobBusy}
            onChange={(e) => setResolveNote(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void resolveManually();
              }
            }}
          />
          <div className="inline-actions">
            <button
              type="button"
              className="btn sm warn"
              disabled={jobBusy}
              onClick={() => void resolveManually()}
            >
              {historyBusy ? t("提交中…", "Saving...") : t("保存并核实", "Save & verify")}
            </button>
            <button
              type="button"
              className="btn sm"
              disabled={jobBusy}
              onClick={() => setResolveOpen(false)}
            >
              {t("取消", "Cancel")}
            </button>
          </div>
        </div>
      )}

      {confirmPurge && currentJob && historyMutable && (
        <div className="task-inline-confirm" role="alert">
          <div>
            {t(
              "将永久删除此任务的详情和脚本内容（不可撤销），仅保留基础防重复记录。",
              "Permanently deletes this job's details and script (irreversible), keeping only basic idempotency metadata.",
            )}
          </div>
          <div className="inline-actions" style={{ marginTop: "8px" }}>
            <button
              type="button"
              className="btn sm danger"
              disabled={jobBusy}
              onClick={() => void mutateHistory(true)}
            >
              {historyBusy
                ? t("清理中…", "Purging...")
                : t("确认永久清理", "Confirm permanent purge")}
            </button>
            <button
              type="button"
              className="btn sm"
              disabled={jobBusy}
              onClick={() => setConfirmPurge(false)}
            >
              {t("取消", "Cancel")}
            </button>
          </div>
        </div>
      )}

      {/* Unified Context-Aware Execution & Archive Footer */}
      <div className="job-exec-foot">
        {pendingApproval ? (
          <>
            <div className="job-exec-summary">
              <span style={{ color: "var(--warn)", fontWeight: 500 }}>
                {t("等待批准", "Pending approval")}
              </span>
              <span
                className="footnote"
                title={t(
                  "执行记录与脚本内容将在本机加密保留 30 天",
                  "Job history and scripts are encrypted and retained locally for 30 days",
                )}
              >
                {detail?.secret_review?.missing?.length
                  ? t("请在 AI 审批中填写机密", "Provide secrets in AI Approvals")
                  : canApproveDirectly
                  ? t("内容已就绪，点击批准即可执行", "Ready to run — click Approve to execute")
                  : tab !== "script"
                    ? t("请先查看命令内容后再批准", "Review the command content before approving")
                    : t(
                        "请确认上方内容并勾选确认后批准",
                        "Review the content above and check the box to approve",
                      )}
              </span>
            </div>
            <div className="inline-actions">
              {requiresExplicitReview && !detail?.secret_review?.missing?.length && (
                <label className="footnote">
                  <input
                    type="checkbox"
                    disabled={tab !== "script" || jobBusy}
                    checked={canApproveDirectly}
                    onChange={(e) =>
                      setReviewedScripts(
                        e.target.checked
                          ? new Set([
                              `${jobID}:${detail?.job.execution_digest}`,
                            ])
                          : new Set(),
                      )
                    }
                  />
                  {t("我已审阅目标和完整内容", "I have reviewed the target and full content")}
                </label>
              )}
              <button
                type="button"
                className="btn sm danger"
                disabled={jobBusy}
                onClick={() => approve(false)}
              >
                {t("拒绝", "Reject")}
              </button>
              {canApproveDirectly ? (
                <button
                  type="button"
                  className="btn sm primary"
                  disabled={jobBusy}
                  onClick={() => approve(true)}
                >
                  {t("批准执行", "Approve & run")} {isMac ? "⌘↵" : ""}
                </button>
              ) : tab !== "script" ? (
                <button
                  type="button"
                  className="btn sm primary"
                  onClick={() => setTab("script")}
                >
                  {currentJob?.file_apply
                    ? t("审阅文件 Diff", "Review file diff")
                    : t("审阅脚本", "Review script")}
                </button>
              ) : (
                <button
                  type="button"
                  className="btn sm primary"
                  disabled
                  title={t("请先勾选左侧「我已审阅目标和完整内容」", "Check the review confirmation box first")}
                >
                  {t("批准执行", "Approve & run")} {isMac ? "⌘↵" : ""}
                </button>
              )}
            </div>
          </>
        ) : currentJob?.state === "unknown" ? (
          <>
            <div className="job-exec-summary">
              <span style={{ color: currentJob.resolved_manually ? "var(--ink-2)" : "var(--danger)" }}>
                {currentJob.resolved_manually
                  ? t("已人工确认（保留原状态）", "Manually verified (original state kept)")
                  : t("远端状态未知", "Remote state unknown")}
              </span>
              <span className="footnote">
                {currentJob.resolved_manually
                  ? currentJob.resolution_note ||
                    t(
                      "已记录核实说明，可正常归档或删除主机。",
                      "Verification recorded; archiving and host deletion are unlocked.",
                    )
                  : t(
                      "请先在服务器上核实进程或文件状态，确认后标记已核实。",
                      "Verify the process or file state on the server, then mark as verified.",
                    )}
              </span>
            </div>
            <div className="inline-actions">
              {manuallyResolvable && !resolveOpen && (
                <>
                  <button
                    type="button"
                    className="link-btn subtle"
                    disabled={jobBusy}
                    onClick={() => {
                      setConfirmPurge(false);
                      setResolveOpen(true);
                    }}
                  >
                    {t("写备注…", "Add note...")}
                  </button>
                  <button
                    type="button"
                    className="btn sm warn"
                    disabled={jobBusy}
                    onClick={() => {
                      setConfirmPurge(false);
                      void resolveManually("");
                    }}
                  >
                    {historyBusy
                      ? t("确认中…", "Verifying...")
                      : t("确认已核实", "Mark verified")}
                  </button>
                </>
              )}
              {historyMutable && (
                <>
                  <button
                    type="button"
                    className="btn sm"
                    disabled={jobBusy}
                    onClick={() => void mutateHistory(false)}
                  >
                    {currentJob.archived
                      ? t("取消归档", "Unarchive")
                      : t("归档记录", "Archive")}
                  </button>
                  <button
                    type="button"
                    className="btn sm danger"
                    disabled={jobBusy}
                    onClick={() => {
                      setResolveOpen(false);
                      setConfirmPurge((v) => !v);
                    }}
                  >
                    {t("永久清理…", "Purge...")}
                  </button>
                </>
              )}
            </div>
          </>
        ) : currentJob && !isTerminalState(currentJob.state) ? (
          <>
            <div className="job-exec-summary">
              {currentJob.cancel_delivered && (
                <span className="footnote">
                  {t("远端已收到取消请求", "Cancel request delivered to remote host")}
                </span>
              )}
              <span className="footnote">
                {detail.delivered_through_seq > 0
                  ? t("AI 已同步读取输出", "Output synced to AI")
                  : t("等待 AI 读取输出", "Waiting for AI to read output")}
              </span>
            </div>
            <button
              type="button"
              className="btn sm danger"
              disabled={jobBusy || currentJob.state === "cancelling"}
              onClick={() =>
                void action(`job:${jobID}`, () => desktopCall("Cancel", jobID))
              }
            >
              {t("取消任务", "Cancel job")}
            </button>
          </>
        ) : (
          <>
            <div className="job-exec-summary">
              {(outputTruncated || currentJob?.resolved_manually) && (
                <span className="footnote">
                  {outputTruncated
                    ? t("仅保留最近 100 万字符", "Retaining last 1M chars only")
                    : ""}
                  {outputTruncated && currentJob?.resolved_manually ? " · " : ""}
                  {currentJob?.resolved_manually
                    ? t("已人工确认", "Manually verified")
                    : ""}
                </span>
              )}
            </div>
            <div className="inline-actions">
              {manuallyResolvable && !resolveOpen && (
                <>
                  <button
                    type="button"
                    className="link-btn subtle"
                    disabled={jobBusy}
                    onClick={() => {
                      setConfirmPurge(false);
                      setResolveOpen(true);
                    }}
                  >
                    {t("写备注…", "Add note...")}
                  </button>
                  <button
                    type="button"
                    className="btn sm warn"
                    disabled={jobBusy}
                    onClick={() => {
                      setConfirmPurge(false);
                      void resolveManually("");
                    }}
                  >
                    {historyBusy
                      ? t("确认中…", "Verifying...")
                      : t("确认已核实", "Mark verified")}
                  </button>
                </>
              )}
              <button
                type="button"
                className="btn sm"
                disabled={jobBusy || !historyMutable}
                onClick={() => void mutateHistory(false)}
              >
                {currentJob?.archived
                  ? t("取消归档", "Unarchive")
                  : t("归档记录", "Archive")}
              </button>
              <button
                type="button"
                className="btn sm danger"
                disabled={jobBusy || !historyMutable}
                onClick={() => {
                  setResolveOpen(false);
                  setConfirmPurge((v) => !v);
                }}
              >
                {t("永久清理…", "Purge...")}
              </button>
            </div>
          </>
        )}
      </div>

    </>
  );
}
