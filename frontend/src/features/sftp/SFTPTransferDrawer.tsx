import { useMemo, useState } from "react";
import { adaptSFTPTransfer, desktopCall, errorText, type SFTPTransferView } from "../../api";
import { renderMessage, translateBackendText, backendMessage, message, useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { useFeedbackStore } from "../../app/state/coreStore";
import { isTerminalTransferState, transferStateLabels } from "./format";
import { formatBytes, formatSpeed } from "../../shared/lib/format";
import { useSFTPTransferStore } from "./sftpStore";

export function SFTPTransferDrawer({
  hostID,
  transfers,
  onSelectConflict,
  onRefreshDir,
}: {
  hostID: string;
  transfers: SFTPTransferView[];
  onSelectConflict: (xfer: SFTPTransferView) => void;
  onRefreshDir: () => void;
}) {
  const { t, locale } = useI18n();
  const [expanded, setExpanded] = useState(true);
  const [busyId, setBusyId] = useState("");
  const [expandedDetails, setExpandedDetails] = useState<Record<string, boolean>>({});
  const upsertItem = useSFTPTransferStore((s) => s.upsertItem);
  const syncError = useSFTPTransferStore((s) => s.syncError);
  const reconcile = useSFTPTransferStore((s) => s.reconcile);
  const pushToast = useFeedbackStore((s) => s.pushToast);

  const summary = useMemo(() => {
    let active = 0;
    let conflicts = 0;
    let done = 0;
    let failed = 0;
    for (const xfer of transfers) {
      if (xfer.state === "awaiting_conflict") {
        conflicts++;
      } else if (!isTerminalTransferState(xfer.state)) {
        active++;
      } else if (xfer.state === "failed") {
        failed++;
      } else {
        done++;
      }
    }
    return { active, conflicts, done, failed };
  }, [transfers]);

  if (transfers.length === 0) return null;

  const cancelTransfer = async (xfer: SFTPTransferView) => {
    setBusyId(xfer.id);
    try {
      const updated = adaptSFTPTransfer(await desktopCall("SFTPCancelTransfer", xfer.id));
      if (updated) upsertItem(updated);
    } catch (err) {
      pushToast(
        message("取消传输失败：{error}", "Failed to cancel transfer: {error}", {
          error: backendMessage(errorText(err)),
        }),
        "error",
      );
    } finally {
      setBusyId("");
    }
  };

  const retryTransfer = async (xfer: SFTPTransferView) => {
    setBusyId(xfer.id);
    try {
      const updated = adaptSFTPTransfer(await desktopCall("SFTPRetryTransfer", xfer.id));
      if (updated) upsertItem(updated);
    } catch (err) {
      pushToast(
        message("重试传输失败：{error}", "Failed to retry transfer: {error}", {
          error: backendMessage(errorText(err)),
        }),
        "error",
      );
    } finally {
      setBusyId("");
    }
  };

  const revealLocal = async (localPath: string) => {
    try {
      await desktopCall("SFTPRevealLocal", localPath);
    } catch (err) {
      pushToast(
        message("打开本地文件位置失败：{error}", "Failed to reveal local file: {error}", {
          error: backendMessage(errorText(err)),
        }),
        "error",
      );
    }
  };

  const clearFinished = async () => {
    try {
      await desktopCall("SFTPClearTransfers", hostID);
      await reconcile(hostID);
    } catch (err) {
      pushToast(
        message("清理传输记录失败：{error}", "Failed to clear transfer history: {error}", {
          error: backendMessage(errorText(err)),
        }),
        "error",
      );
    }
  };

  return (
    <section
      className={`sftp-drawer ${expanded ? "open" : "collapsed"}`}
      aria-label={t("SFTP 传输队列", "SFTP file transfers")}
    >
      <div className="sftp-drawer-head">
        <button
          type="button"
          className="sftp-drawer-toggle"
          aria-expanded={expanded}
          onClick={() => setExpanded((v) => !v)}
        >
          <Icon name={expanded ? "chevronDown" : "chevron"} className="sm" />
          <strong>{t("传输队列", "File transfers")}</strong>
          <span className="sftp-drawer-counts num">
            {summary.conflicts > 0 && <span className="sftp-count-conflict">
              {t("{count} 待确认", summary.conflicts === 1 ? "{count} conflict" : "{count} conflicts", { count: summary.conflicts })}
            </span>}
            {summary.active > 0 && <span>{t("{count} 进行中", "{count} active", { count: summary.active })}</span>}
            {summary.failed > 0 && <span className="sftp-count-failed">{t("{count} 失败", "{count} failed", { count: summary.failed })}</span>}
            {summary.done > 0 && <span>{t("{count} 已结束", "{count} finished", { count: summary.done })}</span>}
          </span>
        </button>
        <div className="inline-actions">
          <button
            type="button"
            className="btn sm"
            title={t("刷新传输状态与目录", "Refresh transfer status and directory")}
            onClick={() => {
              void reconcile(hostID);
              onRefreshDir();
            }}
          >
            {t("刷新状态", "Refresh status")}
          </button>
          {(summary.done > 0 || summary.failed > 0) && (
            <button
              type="button"
              className="btn sm"
              onClick={() => void clearFinished()}
            >
              {t("清理已结束", "Clear finished")}
            </button>
          )}
        </div>
      </div>

      {syncError && (
        <div className="sftp-sync-error" role="alert">
          {t("传输状态未同步，请刷新状态。", "Transfer status is out of sync. Refresh status to retry.")}{" "}
          {renderMessage(syncError, locale)}
        </div>
      )}
      {expanded && (
        <div className="sftp-drawer-list">
          {transfers.map((xfer) => {
            const pct =
              xfer.state === "completed"
                ? 100
                : xfer.total_bytes > 0
                  ? Math.min(
                      99,
                      Math.round((xfer.transferred_bytes / xfer.total_bytes) * 100),
                    )
                  : 0;
            const speed = xfer.state === "running" ? formatSpeed(xfer.speed_bps) : "";
            const isActive = !isTerminalTransferState(xfer.state);
            const isDir = xfer.scope === "directory";
            const route = xfer.direction === "upload"
              ? `${xfer.local_path} → ${xfer.remote_path}`
              : `${xfer.remote_path} → ${xfer.local_path}`;
            const partialDirectoryFailure = xfer.state === "failed" && isDir && (xfer.failed_files ?? 0) > 0;
            const detailCount = (xfer.skipped_entries?.length ?? 0) + (xfer.failed_entries?.length ?? 0);
            const detailsOpen = Boolean(expandedDetails[xfer.id]);
            return (
              <div
                key={xfer.id}
                className={`sftp-xfer-row state-${xfer.state} ${partialDirectoryFailure ? "is-partial-failure" : ""}`}
                data-transfer-id={xfer.id}
              >
                <div className="sftp-xfer-main">
                  <div className="sftp-xfer-title">
                    <Icon
                      name={
                        isDir
                          ? "folder"
                          : xfer.direction === "upload"
                            ? "upload"
                            : "download"
                      }
                      className="sm"
                    />
                    <span className="sftp-xfer-name" title={xfer.remote_path}>
                      {xfer.file_name}
                    </span>
                    <span className={`sftp-state-badge ${xfer.state}`}>
                      {partialDirectoryFailure ? t("部分失败", "Partially failed") : transferStateLabels[xfer.state] ?? xfer.state}
                    </span>
                    {isDir && (
                      <span className="footnote num" style={{ margin: 0 }}>
                        {t("{done}/{total} 文件", "{done}/{total} files", {
                          done: xfer.completed_files ?? 0,
                          total: xfer.total_files ?? 0,
                        })}
                        {(xfer.skipped_files ?? 0) > 0
                          ? t(" · 跳过 {count}", " · {count} skipped", {
                              count: xfer.skipped_files,
                            })
                          : ""}
                      </span>
                    )}
                    <span className="sftp-xfer-metrics num">
                      {xfer.total_bytes > 0
                        ? `${formatBytes(xfer.transferred_bytes)} / ${formatBytes(xfer.total_bytes)}`
                        : xfer.transferred_bytes > 0
                          ? formatBytes(xfer.transferred_bytes)
                          : ""}
                      {speed ? ` · ${speed}` : ""}
                    </span>
                  </div>
                  <div
                    className="sftp-xfer-sub mono"
                    title={route}
                  >
                    {route}
                    {xfer.current_file
                      ? t(" · 当前：{file}", " · Current: {file}", {
                          file: xfer.current_file,
                        })
                      : ""}
                  </div>
                  {(xfer.state === "running" || xfer.state === "canceling") && (
                    <div className="sftp-progress-track" aria-hidden="true">
                      <div
                        className="sftp-progress-bar"
                        style={{ width: `${pct}%` }}
                      />
                    </div>
                  )}
                  {xfer.state === "failed" && xfer.error && !partialDirectoryFailure && (
                    <div className="sftp-xfer-err" role="alert">{translateBackendText(xfer.error.message, locale)}</div>
                  )}
                  {(partialDirectoryFailure || detailCount > 0) && (
                    <div className="sftp-xfer-details-wrap">
                      {partialDirectoryFailure && (
                        <span role="status">
                          {t("部分文件已完成，其余项目需要检查。", "Some files completed. Review the remaining items.")}
                        </span>
                      )}
                      {detailCount > 0 && (
                        <button
                          type="button"
                          className="link-btn subtle"
                          aria-expanded={detailsOpen}
                          onClick={() => setExpandedDetails((prev) => ({ ...prev, [xfer.id]: !prev[xfer.id] }))}
                        >
                          <Icon name={detailsOpen ? "chevronDown" : "chevron"} className="sm" />
                          {detailsOpen
                            ? t("收起明细", "Hide details")
                            : t("查看跳过与失败明细 ({count})", "View skipped & failed details ({count})", { count: detailCount })}
                        </button>
                      )}
                    </div>
                  )}
                  {detailCount > 0 && detailsOpen && (
                    <div className="sftp-xfer-details mono">
                      {(xfer.failed_entries ?? []).map((fe, idx) => (
                        <div key={`f-${idx}`} className="sftp-detail-err">
                          {t("[失败]", "[Failed]")} {fe.path}:{" "}
                          {translateBackendText(fe.message, locale)}
                        </div>
                      ))}
                      {(xfer.skipped_entries ?? []).map((msg, idx) => (
                        <div key={`s-${idx}`} className="sftp-detail-skip">
                          {t("[跳过]", "[Skipped]")}{" "}
                          {translateBackendText(msg, locale)}
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                <div className="sftp-xfer-actions" role="group" aria-label={t("{file} 传输操作", "Transfer actions for {file}", { file: xfer.file_name })}>
                  {(xfer.state === "failed" || xfer.state === "canceled") && (
                    <button
                      type="button"
                      className="btn sm"
                      disabled={busyId === xfer.id}
                      onClick={() => void retryTransfer(xfer)}
                    >
                      {t("重试", "Retry")}
                    </button>
                  )}
                  {xfer.state === "awaiting_conflict" && (
                    <button
                      type="button"
                      className="btn sm primary"
                      onClick={() => onSelectConflict(xfer)}
                    >
                      {t("处理冲突", "Resolve")}
                    </button>
                  )}
                  {isActive && xfer.state !== "canceling" && (
                    <button
                      type="button"
                      className="btn sm"
                      disabled={busyId === xfer.id}
                      onClick={() => void cancelTransfer(xfer)}
                    >
                      {t("取消", "Cancel")}
                    </button>
                  )}
                  {xfer.state === "completed" && xfer.direction === "download" && (
                    <button
                      type="button"
                      className="btn sm"
                      onClick={() => void revealLocal(xfer.local_path)}
                    >
                      {t("显示文件", "Reveal")}
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
