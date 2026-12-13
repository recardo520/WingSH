import { message, useI18n } from "../../shared/i18n";
import { Modal } from "../../shared/ui/Modal";
import { FileBackupsModal } from "../files/FileBackups";
import { SFTPConflictModal } from "./SFTPConflictModal";
import { SFTPSafeEditModal } from "./SFTPSafeEditModal";

import type { SFTPBrowserModel } from "./useSFTPBrowser";

type SFTPBrowserDialogsProps = {
  model: Pick<SFTPBrowserModel,
    | "currentPath"
    | "modal"
    | "setModal"
    | "modalBusy"
    | "modalError"
    | "setModalError"
    | "nameInput"
    | "setNameInput"
    | "modeInput"
    | "setModeInput"
    | "recursiveDelete"
    | "setRecursiveDelete"
    | "setActiveConflictId"
    | "dismissedConflictRef"
    | "loadDirectory"
    | "activeConflict"
    | "submitMkdir"
    | "submitRename"
    | "submitChmod"
    | "submitDelete"
    | "host"
    | "connectionID"
    | "disabled"
  >;
};

export function SFTPBrowserDialogs({ model }: SFTPBrowserDialogsProps) {
 const { t } = useI18n();
 const {
    currentPath,
    modal,
    setModal,
    modalBusy,
    modalError,
    setModalError,
    nameInput,
    setNameInput,
    modeInput,
    setModeInput,
    recursiveDelete,
    setRecursiveDelete,
    setActiveConflictId,
    dismissedConflictRef,
    loadDirectory,
    activeConflict,
    submitMkdir,
    submitRename,
    submitChmod,
    submitDelete,
    host,
    connectionID,
    disabled,
  } = model;
 return (
    <>
      {/* Modals */}
      {modal?.kind === "open_path" && (
        <Modal title={t("按路径打开文件", "Open file by path")} size="sm" close={() => setModal(null)}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (disabled || !connectionID) return;
              if (!nameInput.startsWith("/") || /[\0\r\n]/.test(nameInput)) {
                setModalError(message("请输入远端文件的绝对路径", "Enter an absolute remote file path"));
                return;
              }
              setModal({ kind: "safe_edit", path: nameInput });
            }}
          >
            <div className="dialog-body">
              <label className="sftp-field-label">
                <span>{t("远端文件绝对路径", "Remote absolute file path")}</span>
                <input
                  className="native-input mono"
                  value={nameInput}
                  autoFocus
                  required
                  placeholder="/etc/nginx/nginx.conf"
                  onChange={(e) => {
                    setNameInput(e.target.value);
                    setModalError("");
                  }}
                />
              </label>
              <p className="footnote">
                {t(
                  "直接读取已知路径的文本文件，使用安全编辑与加密备份。",
                  "Read a text file at a known path with Safe edit and encrypted backups.",
                )}
              </p>
              {modalError && <p className="msg-error" role="alert">{modalError}</p>}
            </div>
            <div className="dialog-foot">
              <div className="inline-actions">
                <button type="button" className="btn" onClick={() => setModal(null)}>
                  {t("取消", "Cancel")}
                </button>
                <button type="submit" className="btn primary" disabled={disabled || !connectionID}>
                  {t("打开文件", "Open file")}
                </button>
              </div>
            </div>
          </form>
        </Modal>
      )}
      {activeConflict && (
        <SFTPConflictModal
          transfer={activeConflict}
          onClose={() => {
            dismissedConflictRef.current.add(
              `${activeConflict.id}:${activeConflict.version}`,
            );
            setActiveConflictId("");
          }}
        />
      )}

      {modal?.kind === "safe_edit" && connectionID && (
        <SFTPSafeEditModal
          hostID={host.id}
          connectionID={connectionID}
          remotePath={modal.path}
          onClose={() => setModal(null)}
          onSaved={() => {
            if (currentPath) {
              void loadDirectory(currentPath, { pushHistory: false, silent: true });
            }
          }}
        />
      )}

      {modal?.kind === "backups" && (
        <FileBackupsModal
          hostID={host.id}
          hostName={host.name}
          connectionID={connectionID}
          disabled={disabled}
          onRolledBack={() => {
            if (connectionID && currentPath) {
              void loadDirectory(currentPath, { pushHistory: false, silent: true });
            }
          }}
          onClose={() => setModal(null)}
        />
      )}

      {modal?.kind === "mkdir" && (
        <Modal
          title={t("新建远端文件夹", "New remote folder")}
          size="sm"
          busy={modalBusy}
          close={() => setModal(null)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void submitMkdir();
            }}
          >
            <div className="dialog-body">
              <p className="footnote" style={{ marginTop: 0 }}>
                {t("所在目录：", "Directory: ")}
                <code className="mono">{currentPath}</code>
              </p>
              <label className="sftp-field-label">
                <span>{t("文件夹名称", "Folder name")}</span>
                <input
                  className="native-input"
                  value={nameInput}
                  autoFocus
                  disabled={modalBusy}
                  placeholder={t("例如 releases", "e.g. releases")}
                  onChange={(e) => setNameInput(e.target.value)}
                />
              </label>
              {modalError && (
                <p className="msg-error" role="alert">
                  {modalError}
                </p>
              )}
            </div>
            <div className="dialog-foot">
              <div className="inline-actions">
                <button
                  type="button"
                  className="btn"
                  disabled={modalBusy}
                  onClick={() => setModal(null)}
                >
                  {t("取消", "Cancel")}
                </button>
                <button type="submit" className="btn primary" disabled={modalBusy}>
                  {t("创建", "Create")}
                </button>
              </div>
            </div>
          </form>
        </Modal>
      )}

      {modal?.kind === "rename" && (
        <Modal
          title={t("重命名远端条目", "Rename remote item")}
          size="sm"
          busy={modalBusy}
          close={() => setModal(null)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void submitRename(modal.entry);
            }}
          >
            <div className="dialog-body">
              <p className="footnote" style={{ marginTop: 0 }}>
                {t("原路径：", "Current path: ")}
                <code className="mono">{modal.entry.path}</code>
              </p>
              <label className="sftp-field-label">
                <span>{t("新名称", "New name")}</span>
                <input
                  className="native-input"
                  value={nameInput}
                  autoFocus
                  disabled={modalBusy}
                  onChange={(e) => setNameInput(e.target.value)}
                />
              </label>
              {modalError && (
                <p className="msg-error" role="alert">
                  {modalError}
                </p>
              )}
            </div>
            <div className="dialog-foot">
              <div className="inline-actions">
                <button
                  type="button"
                  className="btn"
                  disabled={modalBusy}
                  onClick={() => setModal(null)}
                >
                  {t("取消", "Cancel")}
                </button>
                <button type="submit" className="btn primary" disabled={modalBusy}>
                  {t("确定重命名", "Rename")}
                </button>
              </div>
            </div>
          </form>
        </Modal>
      )}

      {modal?.kind === "chmod" && (
        <Modal
          title={t("修改权限 (chmod)", "Change permissions (chmod)")}
          size="sm"
          busy={modalBusy}
          close={() => setModal(null)}
        >
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void submitChmod(modal.entry);
            }}
          >
            <div className="dialog-body">
              <p className="footnote" style={{ marginTop: 0 }}>
                {t("目标：", "Target: ")}
                <code className="mono">{modal.entry.path}</code>
                {t("（当前 ", " (current ")}
                <code className="mono">{modal.entry.mode_text}</code>
                {t("）", ")")}
              </p>
              <label className="sftp-field-label">
                <span>{t("八进制权限（0000–0777）", "Octal permissions (0000–0777)")}</span>
                <input
                  className="native-input mono"
                  value={modeInput}
                  autoFocus
                  disabled={modalBusy}
                  placeholder="0644"
                  onChange={(e) => setModeInput(e.target.value)}
                />
              </label>
              <div className="inline-actions" style={{ marginTop: "6px" }}>
                {["0600", "0644", "0755"].map((preset) => (
                  <button
                    key={preset}
                    type="button"
                    className="btn sm mono"
                    onClick={() => setModeInput(preset)}
                  >
                    {preset}
                  </button>
                ))}
              </div>
              {modalError && (
                <p className="msg-error" role="alert">
                  {modalError}
                </p>
              )}
            </div>
            <div className="dialog-foot">
              <div className="inline-actions">
                <button
                  type="button"
                  className="btn"
                  disabled={modalBusy}
                  onClick={() => setModal(null)}
                >
                  {t("取消", "Cancel")}
                </button>
                <button type="submit" className="btn primary" disabled={modalBusy}>
                  {t("应用权限", "Apply")}
                </button>
              </div>
            </div>
          </form>
        </Modal>
      )}

      {modal?.kind === "delete" && (
        <Modal
          title={t("确认删除远端条目", "Delete remote item")}
          size="sm"
          busy={modalBusy}
          close={() => setModal(null)}
        >
          <div className="dialog-body">
            <p style={{ marginTop: 0 }}>
              {t("即将永久删除：", "Permanently delete: ")}
              <code className="mono" style={{ overflowWrap: "anywhere" }}>
                {modal.entry.path}
              </code>
            </p>
            {modal.entry.type === "symlink" && (
              <p className="msg-notice" role="status">
                {t(
                  "此条目为符号链接，仅删除链接本身，不会删除其指向的目标文件或目录。",
                  "This is a symlink. Only the link itself will be deleted, not its target.",
                )}
              </p>
            )}
            {modal.entry.type === "dir" && (
              <>
                <label className="sftp-checkbox-row">
                  <input
                    type="checkbox"
                    checked={recursiveDelete}
                    disabled={modalBusy}
                    onChange={(e) => setRecursiveDelete(e.target.checked)}
                  />
                  <span>
                    {t(
                      "递归删除整个目录及其全部子内容（子符号链接仅删链接本身）",
                      "Recursively delete the entire directory and all contents (nested symlinks only remove the links)",
                    )}
                  </span>
                </label>
                {recursiveDelete ? (
                  <p className="msg-warn" role="alert">
                    {t(
                      "将删除该目录内的全部文件与子目录，此操作不可恢复，请确认路径无误。",
                      "All files and subdirectories inside will be permanently deleted. Verify the path carefully.",
                    )}
                  </p>
                ) : (
                  <p className="msg-notice" role="status">
                    {t(
                      "未勾选递归时仅删除空目录；若目录非空将会拒绝删除并保持原样。",
                      "Without recursive delete, only empty directories can be removed; non-empty directories remain untouched.",
                    )}
                  </p>
                )}
              </>
            )}
            <p className="msg-warn" role="alert">
              {t(
                "SFTP 删除不可通过「文件修改备份」回滚，请确认后再操作。",
                "SFTP deletions cannot be rolled back from file backups. Confirm before proceeding.",
              )}
            </p>
            {modalError && (
              <p className="msg-error" role="alert">
                {modalError}
              </p>
            )}
          </div>
          <div className="dialog-foot">
            <div className="inline-actions">
              <button
                type="button"
                className="btn"
                disabled={modalBusy}
                onClick={() => setModal(null)}
              >
                {t("取消", "Cancel")}
              </button>
              <button
                type="button"
                className="btn danger"
                disabled={modalBusy}
                onClick={() => void submitDelete(modal.entry)}
              >
                {t("确认删除", "Delete")}
              </button>
            </div>
          </div>
        </Modal>
      )}
    </>
  );
}
