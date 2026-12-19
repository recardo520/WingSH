import { Toolbar } from "../../shared/patterns";
import { Button } from "../../shared/ui/Controls";
import { useEffect, useState } from "react";
import {
  adaptSFTPDropCommitResult,
  desktopCall,
  errorText,
} from "../../api";
import { translateBackendText, useI18n, useMessageState, message, backendMessage } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { Modal } from "../../shared/patterns/Modal";
import { useCoreDataStore, useFeedbackStore } from "../../app/state/coreStore";
import { formatBytes } from "../../shared/lib/format";
import { ensureSFTPTransferBridge, useSFTPTransferStore } from "./sftpStore";

export function SFTPDropConfirmModal() {
  const { t, locale } = useI18n();
  useEffect(ensureSFTPTransferBridge, []);

  const drop = useSFTPTransferStore((s) => s.pendingDrops[0] ?? null);
  const removeDrop = useSFTPTransferStore((s) => s.removeDrop);
  const upsertItem = useSFTPTransferStore((s) => s.upsertItem);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const pushToast = useFeedbackStore((s) => s.pushToast);

  const [busy, setBusy] = useState(false);
  const [error, setError] = useMessageState();

  if (!drop) return null;

  const hostName = hostMap.get(drop.host_id)?.name ?? drop.host_id;
  const supportedCount = drop.items.filter((i) => i.supported).length;
  const unsupportedCount = drop.items.length - supportedCount;

  const dismiss = async () => {
    if (busy) return;
    setError("");
    removeDrop(drop.drop_id);
    try {
      await desktopCall("SFTPDismissDrop", drop.drop_id);
    } catch {
      // Ignore cleanup errors on dismiss.
    }
  };

  const commit = async () => {
    if (busy || supportedCount === 0) return;
    setBusy(true);
    setError("");
    try {
      const res = adaptSFTPDropCommitResult(await desktopCall(
        "SFTPCommitDrop",
        drop.drop_id,
        "ask",
      ));
      for (const tr of res?.transfers ?? []) {
        upsertItem(tr);
      }
      if (res?.errors?.length) {
        const parts = res.errors.map((_, index) => `{item${index}}`);
        const joined = message(parts.join("；"), parts.join("; "),
          Object.fromEntries(res.errors.map((error, index) => [`item${index}`, backendMessage(error)])),
        );
        pushToast(
          message("部分拖放项入队失败：{errors}", "Some dropped items failed to queue: {errors}", {
            errors: joined,
          }),
          "warn",
        );
      }
      removeDrop(drop.drop_id);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={t("确认拖放上传", "Confirm drop upload")}
      titleBadge={
        <span className="stab-pill accent">
          {t("已锁定投放目标", "Drop target locked")}
        </span>
      }
      size="md"
      busy={busy}
      close={() => void dismiss()}
    >
      <div className="dialog-body">
        <div className="sftp-conflict-meta">
          <div>
            <span className="muted">{t("目标主机：", "Target host: ")}</span>
            <strong>{hostName}</strong>
          </div>
          <div>
            <span className="muted">{t("远端目录：", "Remote directory: ")}</span>
            <code className="mono" style={{ overflowWrap: "anywhere" }}>
              {drop.remote_dir}
            </code>
          </div>
        </div>

        <div className="sftp-drop-list" aria-label={t("待上传拖放条目", "Dropped items to upload")}>
          {drop.items.map((item) => (
            <div
              key={item.local_path}
              className={`sftp-drop-item ${item.supported ? "" : "unsupported"}`}
            >
              <Icon
                name={
                  item.kind === "dir"
                    ? "folder"
                    : item.kind === "symlink"
                      ? "link"
                      : "file"
                }
                className="sm"
              />
              <span className="sftp-drop-name mono" title={item.local_path}>
                {item.name}
              </span>
              <span className="sftp-drop-meta">
                {item.supported
                  ? item.kind === "dir"
                    ? t("文件夹（逐文件上传）", "Folder (file by file)")
                    : formatBytes(item.size)
                  : item.reason
                    ? translateBackendText(item.reason, locale)
                    : t("不支持上传", "Unsupported")}
              </span>
            </div>
          ))}
        </div>

        <p className="msg-notice" role="status" style={{ marginBottom: 0 }}>
          {t(
            "文件夹将按文件逐个上传（跳过符号链接）；同名覆盖不会生成安全编辑备份。",
            "Folders upload file by file (symlinks skipped). Overwriting does not create Safe edit backups.",
          )}
        </p>

        {error && (
          <p className="msg-error" role="alert">
            {error}
          </p>
        )}
      </div>

      <div className="dialog-foot">
        <div className="dialog-foot-left footnote">
          {t("可上传 {count} 项", "{count} ready to upload", {
            count: supportedCount,
          })}
          {unsupportedCount > 0
            ? t(" · 忽略 {count} 项", " · {count} skipped", {
                count: unsupportedCount,
              })
            : ""}
        </div>
        <Toolbar layout="inline">
          <Button
            disabled={busy}
            onClick={() => void dismiss()}
          >
            {t("取消", "Cancel")}
          </Button>
          <Button
            variant="primary"
            disabled={busy || supportedCount === 0 || Boolean(error)}
            onClick={() => void commit()}
          >
            {t("上传到「{host}」", 'Upload to "{host}"', { host: hostName })}
          </Button>
        </Toolbar>
      </div>
    </Modal>
  );
}
