import { useState } from "react";
import { adaptSFTPTransfer, desktopCall, errorText, type SFTPTransferView } from "../../api";
import { useI18n, useMessageState } from "../../shared/i18n";
import { Modal } from "../../shared/ui/Modal";
import { formatBytes, formatModTime } from "../../shared/lib/format";
import { useSFTPTransferStore } from "./sftpStore";

export function SFTPConflictModal({
  transfer,
  onClose,
}: {
  transfer: SFTPTransferView;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useMessageState();
  const [applyToBatch, setApplyToBatch] = useState(false);
  const upsertItem = useSFTPTransferStore((s) => s.upsertItem);
  const reconcile = useSFTPTransferStore((s) => s.reconcile);
  const conflict = transfer.conflict;
  if (!conflict) return null;

  const isNonAtomic = conflict.kind === "non_atomic_overwrite";
  const isUpload = transfer.direction === "upload";

  const resolve = async (
    action: "overwrite" | "overwrite_non_atomic" | "skip" | "rename" | "cancel",
  ) => {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const updated = adaptSFTPTransfer(await desktopCall("SFTPResolveConflict", {
        transfer_id: transfer.id,
        version: transfer.version,
        action,
        apply_to_batch: Boolean(conflict.supports_apply_all && applyToBatch),
      }));
      if (updated) upsertItem(updated);
      onClose();
    } catch (err) {
      setError(errorText(err));
      void reconcile(transfer.host_id);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={
        isNonAtomic
          ? t("覆盖前确认（断线有风险）", "Confirm overwrite (disconnect risk)")
          : t("目标文件已存在", "Destination already exists")
      }
      size="sm"
      busy={busy}
      close={onClose}
    >
      <div className="dialog-body">
        <p style={{ marginTop: 0 }}>
          {isUpload ? t("上传目标：", "Upload target: ") : t("本地保存目标：", "Local save target: ")}
          <code className="mono" style={{ overflowWrap: "anywhere" }}>
            {conflict.target_path}
          </code>
        </p>

        {conflict.relative_path && (
          <p className="footnote" style={{ marginTop: "-4px" }}>
            {t("目录内子文件：", "File in directory: ")}
            <code className="mono">{conflict.relative_path}</code>
          </p>
        )}

        <div className="sftp-conflict-meta">
          <div>
            <span className="muted">{t("现有类型：", "Existing type: ")}</span>
            <span>
              {conflict.existing_type === "symlink"
                ? t("符号链接{target}", "Symlink{target}", {
                    target: conflict.symlink_target
                      ? ` → ${conflict.symlink_target}`
                      : "",
                  })
                : conflict.existing_type === "dir"
                  ? t("目录", "Directory")
                  : t("普通文件", "Regular file")}
            </span>
          </div>
          {conflict.existing_size !== undefined && (
            <div>
              <span className="muted">{t("现有大小：", "Existing size: ")}</span>
              <span className="num">{formatBytes(conflict.existing_size)}</span>
            </div>
          )}
          {conflict.existing_mode && (
            <div>
              <span className="muted">{t("现有权限：", "Existing mode: ")}</span>
              <span className="mono">{conflict.existing_mode}</span>
            </div>
          )}
          {conflict.existing_mod_time && (
            <div>
              <span className="muted">{t("修改时间：", "Modified: ")}</span>
              <span className="num">{formatModTime(conflict.existing_mod_time)}</span>
            </div>
          )}
        </div>

        {conflict.existing_type === "symlink" && isUpload && (
          <p className="msg-warn" role="alert">
            {t(
              "远端目标是一个符号链接。覆盖操作会替换该符号链接本身，不会穿透写入链接指向的原文件。",
              "The remote destination is a symlink. Overwriting replaces the symlink itself without writing through to its target.",
            )}
          </p>
        )}

        {isNonAtomic ? (
          <p className="msg-warn" role="alert">
            {t(
              "当前服务器不支持安全覆盖。继续覆盖会先删除远端原文件再写入新文件，中途断线可能导致原文件丢失，且无本地备份。",
              "This server does not support atomic overwrite. Continuing deletes the existing remote file before writing the new one; a disconnect may lose the original with no local backup.",
            )}
          </p>
        ) : (
          isUpload && (
            <p className="msg-notice" role="status">
              {t(
                "直接覆盖不会写入本地加密备份，无法回滚；修改关键配置文件建议使用「安全编辑（带备份）」。",
                'Direct overwrite does not create an encrypted backup and cannot be rolled back. Use "Safe edit (with backup)" for critical config files.',
              )}
            </p>
          )
        )}

        {conflict.supports_apply_all && (
          <label className="sftp-checkbox-row">
            <input
              type="checkbox"
              checked={applyToBatch}
              disabled={busy}
              onChange={(e) => setApplyToBatch(e.target.checked)}
            />
            <span>
              {t(
                "对本目录其余同类冲突应用相同操作",
                "Apply to remaining similar conflicts in this directory",
              )}
            </span>
          </label>
        )}

        {error && (
          <p className="msg-error" role="alert">
            {error}
          </p>
        )}
      </div>

      <div className="dialog-foot">
        <div className="dialog-foot-left">
          <button
            type="button"
            className="btn sm"
            disabled={busy}
            onClick={() => void resolve("cancel")}
          >
            {t("取消传输", "Cancel transfer")}
          </button>
        </div>
        <div className="inline-actions">
          <button
            type="button"
            className="btn sm"
            disabled={busy}
            onClick={() => void resolve("skip")}
          >
            {t("跳过", "Skip")}
          </button>
          {!isNonAtomic && (
            <button
              type="button"
              className="btn sm"
              disabled={busy}
              onClick={() => void resolve("rename")}
            >
              {t("自动重命名", "Keep both / Rename")}
            </button>
          )}
          {isNonAtomic ? (
            <button
              type="button"
              className="btn sm danger"
              disabled={busy}
              onClick={() => void resolve("overwrite_non_atomic")}
            >
              {t("仍要覆盖", "Overwrite anyway")}
            </button>
          ) : (
            <button
              type="button"
              className="btn sm danger"
              disabled={busy}
              onClick={() => void resolve("overwrite")}
            >
              {t("覆盖原文件", "Overwrite")}
            </button>
          )}
        </div>
      </div>
    </Modal>
  );
}
