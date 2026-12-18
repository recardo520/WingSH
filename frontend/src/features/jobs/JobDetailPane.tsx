import { useCoreActions, useCoreDataStore } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/stores/navigationStore";
import { SFTPSafeEditModal } from "../sftp/SFTPSafeEditModal";
import { FileBackupsModal } from "../files/FileBackups";
import { StateLabel } from "./StateLabel";
import { formatBytes } from "../../shared/lib/format";
import { fullDateTime, uploadPhaseLabel } from "./jobDetailPresentation";
import { memo, useState } from "react";
import { readyConnectionsForHost, isMac, terminal as isTerminalState } from "../../api";
import { useI18n, message, translateBackendText } from "../../shared/i18n";
import { EmptyState } from "../../shared/ui/EmptyState";
import { Icon } from "../../shared/ui/Icon";
import { OPEN_MODAL_SELECTOR } from "../../shared/ui/Modal";
import { ViewTabs } from "./ExecutionTabs";

import { useJobDetail, type JobDetailProps } from "./useJobDetail";
import { JobOutputPanel } from "./JobOutputPanel";
import { JobScriptPanel } from "./JobScriptPanel";
import { JobInfoPanel } from "./JobInfoPanel";
import { JobActions } from "./JobActions";
export { isUnresolvedJob, canChangeHistory, canResolveManually } from "./jobDetailPresentation";

export const JobDetailPane = memo(function JobDetailPane(props: JobDetailProps) {
  const { t, locale } = useI18n();
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const { connectHost, openTrustForHost, openMfaForHost } = useCoreActions();
  const [backupJobId, setBackupJobId] = useState("");
  const [fileJobId, setFileJobId] = useState("");
  const model = useJobDetail(props);
  const {
    jobID,
    host,
    visible,
    onOpenHostTerminal,
    copyText,
    tab,
    setTab,
    wrap,
    setWrap,
    following,
    setFollowing,
    setFollowTrigger,
    detailError,
    detailErrorCode,
    outputHasData,
    pageHasMore,
    setReloadOutput,
    readFrom,
    outputSearchOpen,
    setOutputSearchOpen,
    outputBufferRef,
    detail,
    currentJob,
    pendingApproval,
    approve,
  } = model;
  const readyConnection = host ? readyConnectionsForHost(snapshot?.connections ?? [], host.id)[0] : undefined;
  if (!jobID) {
    return (
      <section className="md-detail-pane" aria-label={t("任务详情", "Job details")}>
        <EmptyState icon="clock" title={t("选择一条任务查看详情", "Select a job to view details")}>
          {t(
            "点击左侧任务查看输出和执行详情。",
            "Select a job on the left to view its output and execution details.",
          )}
        </EmptyState>
      </section>
    );
  }

  return (
    <section
      className="md-detail-pane"
      aria-label={t("任务详情", "Job details")}
      onKeyDown={(e) => {
        if (
          !visible ||
          e.defaultPrevented ||
          e.nativeEvent.isComposing ||
          e.nativeEvent.keyCode === 229 ||
          e.repeat
        ) {
          return;
        }
        const target = e.target as HTMLElement;
        if (
          target.closest(
            `${OPEN_MODAL_SELECTOR}, .xterm, textarea, [contenteditable=true]`,
          ) ||
          (target instanceof HTMLInputElement && target.type !== "checkbox")
        ) {
          return;
        }
        if (
          (e.metaKey || e.ctrlKey) &&
          !e.altKey &&
          e.key.toLowerCase() === "f" &&
          tab === "output" &&
          jobID
        ) {
          e.preventDefault();
          e.stopPropagation();
          setOutputSearchOpen(true);
          return;
        }
        if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key === "Enter" && pendingApproval) {
          e.preventDefault();
          e.stopPropagation();
          approve(true);
        }
      }}
    >
      {currentJob && <div className="job-result" aria-label={t("执行结果", "Execution result")}>
        <div className="job-result-line">
          <strong>{props.hostLabel}</strong>
          <StateLabel job={currentJob} />
          {currentJob.remote_exit_code != null && <span className="mono">{t("退出码 {code}", "Exit code {code}", { code: currentJob.remote_exit_code })}</span>}
          <time className="muted" title={t("创建时间", "Created at")}>{fullDateTime(currentJob.created_at)}</time>
        </div>
        {currentJob.error && <div className="job-result-error" role="status">
          <span title={currentJob.error.code}>{translateBackendText(currentJob.error.message, locale)}</span>
          {host && snapshot?.connections.some((c) => c.host_id === host.id && c.state === "awaiting_user_action") && <button type="button" className="btn sm" onClick={() => {
            const conn = snapshot.connections.find((c) => c.host_id === host.id && c.state === "awaiting_user_action");
            if (snapshot.trust.some((item) => item.connection_id === conn?.id)) openTrustForHost(host.id);
            else if (snapshot.authentication?.some((item) => item.connection_id === conn?.id)) openMfaForHost(host.id);
            else void connectHost(host, { autoOpenTerminal: false });
          }}>{t("完成连接认证", "Complete authentication")}</button>}
          {currentJob.error.code === "FILE_CONFLICT" && currentJob.file_apply && !currentJob.file_apply.upload_id && !currentJob.file_apply.project_secret && host && <button type="button" className="btn sm" onClick={() => {
            if (readyConnection) setFileJobId(jobID);
            else void connectHost(host, { autoOpenTerminal: false });
          }}>{readyConnection ? t("读取当前文件", "Read current file") : t("连接以核对文件", "Connect to check file")}</button>}
        </div>}
        {currentJob.file_apply && <div className="job-result-line">
          <code className="job-result-path" title={currentJob.file_apply.path}>{currentJob.file_apply.project_secret ? t("项目机密", "Project secrets") : currentJob.file_apply.path}</code>
          {currentJob.file_apply.upload_id ? <span className="mono">{formatBytes(currentJob.file_apply.size)}</span> : <>
            {(pendingApproval || (tab !== "script" && (tab !== "output" || !model.outputStrip))) && (
              <button type="button" className="link-btn" onClick={() => setTab("script")}>{t("查看变更", "View changes")}</button>
            )}
            {!currentJob.file_apply.project_secret && <button type="button" className="link-btn" onClick={() => setBackupJobId(jobID)}>{t("备份与回滚", "Backups & rollback")}</button>}
          </>}
        </div>}
        {currentJob.file_apply?.upload_id && <div className="job-result-line" role="status" aria-label={t("上传进度", "Upload progress")}>
          <span>{isTerminalState(currentJob.state) && currentJob.state !== "succeeded" ? t("上传已停止", "Upload stopped") : uploadPhaseLabel(currentJob.file_evidence?.phase)}</span>
          {currentJob.file_evidence?.phase && <>
            <span className="mono">{formatBytes(currentJob.file_evidence.transferred_bytes ?? 0)} / {formatBytes(currentJob.file_evidence.total_bytes ?? currentJob.file_apply.size)}</span>
            {!isTerminalState(currentJob.state) && <progress aria-label={uploadPhaseLabel(currentJob.file_evidence.phase)} max={currentJob.file_evidence.total_bytes || currentJob.file_apply.size || 1} value={currentJob.file_evidence.transferred_bytes ?? 0} />}
            {!!currentJob.file_evidence.speed_bps && !isTerminalState(currentJob.state) && <span className="mono">{formatBytes(currentJob.file_evidence.speed_bps)}/s</span>}
          </>}
          {isTerminalState(currentJob.state) && currentJob.state !== "succeeded" && currentJob.file_evidence?.phase && <span>{t("停止阶段：{phase}", "Stopped during: {phase}", { phase: uploadPhaseLabel(currentJob.file_evidence.phase) })}</span>}
          {isTerminalState(currentJob.state) && currentJob.file_evidence?.state === "not_applied" && <span>{t("目标文件未提交", "Target file not committed")}</span>}
        </div>}
      </div>}
      {backupJobId === jobID && currentJob?.file_apply && <FileBackupsModal
        key={jobID} hostID={currentJob.host_id} hostName={props.hostLabel} path={currentJob.file_apply.path}
        connectionID={readyConnection?.id}
        onClose={() => setBackupJobId("")}
      />}
      {fileJobId === jobID && currentJob?.file_apply && readyConnection && <SFTPSafeEditModal
        key={jobID} hostID={currentJob.host_id} connectionID={readyConnection.id} remotePath={currentJob.file_apply.path}
        onClose={() => setFileJobId("")}
      />}
      <div className="sub-tabbar">
        <ViewTabs value={tab} onChange={setTab} />
        <div className="task-detail-tools">
          {tab === "output" && (
            <>
              <button
                type="button"
                className={`tb-icon ${wrap ? "active" : ""}`}
                aria-label={t("自动换行", "Word wrap")}
                aria-pressed={wrap}
                title={t("自动换行", "Word wrap")}
                onClick={() => setWrap((w) => !w)}
              >
                <Icon name="wrap" />
              </button>
              <button
                type="button"
                className={`tb-icon ${outputSearchOpen ? "active" : ""}`}
                aria-label={t("搜索历史输出", "Search output history")}
                aria-pressed={outputSearchOpen}
                title={t(
                  "搜索已保留历史输出 ({shortcut})",
                  "Search retained output ({shortcut})",
                  { shortcut: isMac ? "⌘F" : "Ctrl+F" },
                )}
                onClick={() => setOutputSearchOpen((v) => !v)}
              >
                <Icon name="search" className="sm" />
              </button>
              {!isTerminalState(currentJob?.state ?? "") && (
                <button
                  type="button"
                  className={`tb-icon ${following ? "active" : ""}`}
                  aria-label={t("跟随最新输出", "Follow latest output")}
                  aria-pressed={following}
                  title={t("跟随最新输出", "Follow latest output")}
                  onClick={() =>
                    setFollowing((prev) => {
                      const next = !prev;
                      if (next) setFollowTrigger((n) => n + 1);
                      return next;
                    })
                  }
                >
                  <Icon name="arrowDown" />
                </button>
              )}
            </>
          )}
          {tab !== "info" && detail && (
            <button
              type="button"
              className="tb-icon"
              disabled={tab === "script" ? !detail.script : !outputHasData}
              aria-label={
                tab === "script"
                  ? t("复制完整脚本", "Copy full script")
                  : pageHasMore || readFrom > 0
                    ? t("复制当前页输出", "Copy current page output")
                    : t("复制当前输出", "Copy current output")
              }
              title={
                tab === "script"
                  ? t("复制完整脚本", "Copy full script")
                  : pageHasMore || readFrom > 0
                    ? t("复制当前页输出", "Copy current page output")
                    : t("复制当前输出", "Copy current output")
              }
              onClick={() =>
                void copyText(
                  tab === "script"
                    ? detail.script
                    : outputBufferRef.current!.getFullText(),
                  tab === "script"
                    ? message("已复制完整脚本", "Full script copied")
                    : pageHasMore || readFrom > 0
                      ? message("已复制当前页输出", "Current page output copied")
                      : message("已复制任务输出", "Job output copied"),
                )
              }
            >
              <Icon name="copy" />
            </button>
          )}
          {host && onOpenHostTerminal && (
            <button
              type="button"
              className="btn sm task-open-term-btn"
              aria-label={t("打开终端", "Open terminal")}
              title={t("切换到「{name}」会话终端", "Switch to \"{name}\" terminal session", {
                name: host.name,
              })}
              onClick={() => onOpenHostTerminal(host)}
            >
              <Icon name="terminal" className="sm" />
              <span className="btn-label">{t("打开终端", "Open terminal")}</span>
            </button>
          )}
        </div>
      </div>

      {detailError && (
        <div className="global-alert error" role="alert">
          <span className="global-alert-text">{detailError}</span>
          {detailErrorCode === "REDACTION_MODEL_UNAVAILABLE" && <button type="button" className="btn sm" onClick={() => useNavigationStore.getState().openJobPrivacy(currentJob?.host_id ?? host?.id ?? "", jobID)}>{t("检查隐私模型", "Check privacy model")}</button>}
          <button
            type="button"
            className="btn sm"
            onClick={() => setReloadOutput((n) => n + 1)}
          >
            {t("重试读取", "Retry")}
          </button>
        </div>
      )}

      {!detail ? (
        <EmptyState
          icon="file"
          title={
            detailError
              ? t("任务读取失败", "Failed to load job")
              : t("正在读取任务…", "Loading job...")
          }
        >
          {detailError
            ? t("请重试读取任务详情与输出。", "Retry loading job details and output.")
            : t("获取执行脚本、参数与输出…", "Fetching script, parameters, and output...")}
        </EmptyState>
      ) : (
        <>
          <JobOutputPanel model={model} />

          <JobScriptPanel model={{...model, detail}} />

          <JobInfoPanel model={{...model, detail}} />

          <JobActions model={{...model, detail}} />

        </>
      )}
    </section>
  );
});
