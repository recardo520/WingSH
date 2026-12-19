import { SearchInput, Toolbar } from "../../shared/patterns";
import { Button, ButtonBase, IconButton, Input } from "../../shared/ui/Controls";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { isDownloadableFile, normalizeRemotePath, safeEditEligibility } from "./format";

import type { SFTPBrowserModel } from "./useSFTPBrowser";

type SFTPToolbarProps = {
  model: Pick<SFTPBrowserModel,
    | "currentPath"
    | "homePath"
    | "loading"
    | "uploadPicker"
    | "history"
    | "historyIdx"
    | "editingPath"
    | "setEditingPath"
    | "pathDraft"
    | "setPathDraft"
    | "filter"
    | "setFilter"
    | "showHidden"
    | "setShowHidden"
    | "setModal"
    | "setModalError"
    | "setNameInput"
    | "loadDirectory"
    | "goBack"
    | "goForward"
    | "goUp"
    | "handleUploadPick"
    | "handleUploadDirPick"
    | "handleDownload"
    | "openSafeEdit"
    | "openMkdirModal"
    | "openDeleteModal"
    | "breadcrumbs"
    | "selectedEntry"
    | "disabled"
  >;
};

export function SFTPToolbar({ model }: SFTPToolbarProps) {
 const { t } = useI18n();
 const {
    currentPath,
    homePath,
    loading,
    uploadPicker,
    history,
    historyIdx,
    editingPath,
    setEditingPath,
    pathDraft,
    setPathDraft,
    filter,
    setFilter,
    showHidden,
    setShowHidden,
    setModal,
    setModalError,
    setNameInput,
    loadDirectory,
    goBack,
    goForward,
    goUp,
    handleUploadPick,
    handleUploadDirPick,
    handleDownload,
    openSafeEdit,
    openMkdirModal,
    openDeleteModal,
    breadcrumbs,
    selectedEntry,
    disabled,
  } = model;
 return (
    <>
          {/* Top navigation & path bar */}
          <Toolbar className="sftp-toolbar">
            <div className="sftp-nav-btns">
              <IconButton
                aria-label={t("后退", "Back")}
                title={t("后退", "Back")}
                disabled={historyIdx <= 0 || loading}
                onClick={goBack}
              >
                <Icon name="arrowLeft" className="sm" />
              </IconButton>
              <IconButton
                aria-label={t("前进", "Forward")}
                title={t("前进", "Forward")}
                disabled={historyIdx < 0 || historyIdx >= history.length - 1 || loading}
                onClick={goForward}
              >
                <Icon name="arrowRight" className="sm" />
              </IconButton>
              <IconButton
                aria-label={t("上级目录", "Parent directory")}
                title={t("上级目录", "Parent directory")}
                disabled={!currentPath || currentPath === "/" || loading}
                onClick={goUp}
              >
                <Icon name="arrowUp" className="sm" />
              </IconButton>
              <IconButton
                aria-label={t("主目录", "Home directory")}
                title={
                  homePath
                    ? t("主目录 ({path})", "Home directory ({path})", { path: homePath })
                    : t("主目录", "Home directory")
                }
                disabled={loading}
                onClick={() => void loadDirectory(homePath || "~", { pushHistory: true })}
              >
                <Icon name="home" className="sm" />
              </IconButton>
            </div>

            {editingPath ? (
              <form
                className="sftp-path-form"
                onSubmit={(e) => {
                  e.preventDefault();
                  const next = normalizeRemotePath(pathDraft);
                  setEditingPath(false);
                  void loadDirectory(next, { pushHistory: true });
                }}
              >
                <Input
                  aria-label={t("远端目录路径", "Remote directory path")}
                  className="mono"
                  value={pathDraft}
                  autoFocus
                  onChange={(e) => setPathDraft(e.target.value)}
                  onBlur={() => setEditingPath(false)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") {
                      setPathDraft(currentPath);
                      setEditingPath(false);
                    }
                  }}
                />
              </form>
            ) : (
              <div
                className="sftp-breadcrumbs"
                role="navigation"
                aria-label={t("远端路径面包屑", "Remote path breadcrumbs")}
                onDoubleClick={() => {
                  setPathDraft(currentPath || "/");
                  setEditingPath(true);
                }}
              >
                {breadcrumbs.map((crumb, idx) => (
                  <span key={crumb.path} className="sftp-crumb-item">
                    {idx > 1 && <span className="sftp-crumb-sep">/</span>}
                    <ButtonBase
                      className={`sftp-crumb-btn ${idx === breadcrumbs.length - 1 ? "current" : ""}`}
                      aria-current={idx === breadcrumbs.length - 1 ? "page" : undefined}
                      onClick={() => void loadDirectory(crumb.path, { pushHistory: true })}
                    >
                      {crumb.label}
                    </ButtonBase>
                  </span>
                ))}
                <IconButton
                  className="sftp-crumb-edit"
                  aria-label={t("手动输入路径", "Enter path manually")}
                  title={t("手动输入路径", "Enter path manually")}
                  onClick={() => {
                    setPathDraft(currentPath || "/");
                    setEditingPath(true);
                  }}
                >
                  <Icon name="edit" className="sm" />
                </IconButton>
              </div>
            )}

            <div className="sftp-filter-group">
              <SearchInput
                type="search"
                aria-label={t("过滤当前目录", "Filter current directory")}
                className="sftp-filter-input"
                placeholder={t("过滤文件名…", "Filter files…")}
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
              />
              <Button
                aria-pressed={showHidden}
                title={t("显示或隐藏以点开头的隐藏文件", "Show or hide dotfiles")}
                onClick={() => setShowHidden((v) => !v)}
              >
                <Icon name="eye" className="sm" />
                <span>{t("隐藏文件", "Hidden files")}</span>
              </Button>
              <IconButton
                aria-label={t("刷新目录", "Refresh directory")}
                title={t("刷新目录", "Refresh directory")}
                disabled={loading}
                onClick={() => void loadDirectory(currentPath || "", { pushHistory: false })}
              >
                <Icon name="refresh" className="sm" />
              </IconButton>
            </div>
          </Toolbar>

          {/* Action bar: directory actions | selected-item actions — utilities on right */}
          <Toolbar className="sftp-actionbar">
            <Toolbar layout="inline">
              <Button
                variant="primary" size="sm"
                aria-label={t("上传文件", "Upload files")}
                loading={uploadPicker === "files"}
                disabled={disabled || !currentPath || uploadPicker !== null}
                onClick={() => void handleUploadPick()}
              >
                <Icon name="upload" className="sm" />
                <span>{uploadPicker === "files" ? t("正在选择文件…", "Choosing files…") : t("上传文件", "Upload files")}</span>
              </Button>
              <Button
                variant="plain" size="sm"
                aria-label={t("上传文件夹", "Upload folder")}
                loading={uploadPicker === "folder"}
                disabled={disabled || !currentPath || uploadPicker !== null}
                onClick={() => void handleUploadDirPick()}
              >
                <Icon name="folderPlus" className="sm" />
                <span>{uploadPicker === "folder" ? t("正在选择文件夹…", "Choosing a folder…") : t("上传文件夹", "Upload folder")}</span>
              </Button>
              <Button
                variant="plain" size="sm"
                disabled={disabled || !currentPath}
                onClick={openMkdirModal}
              >
                <Icon name="plus" className="sm" />
                <span>{t("新建文件夹", "New folder")}</span>
              </Button>
              <span className="sftp-action-sep" aria-hidden="true" />
              <Button
                variant="plain" size="sm"
                disabled={disabled || !selectedEntry ||
                  (selectedEntry.type !== "dir" && !isDownloadableFile(selectedEntry))}
                onClick={() => selectedEntry && void handleDownload(selectedEntry)}
              >
                <Icon name="download" className="sm" />
                <span>{t("下载", "Download")}</span>
              </Button>
              <Button
                variant="plain" size="sm"
                disabled={disabled || !selectedEntry || !safeEditEligibility(selectedEntry).ok}
                onClick={() => selectedEntry && openSafeEdit(selectedEntry)}
              >
                <Icon name="edit" className="sm" />
                <span>{t("安全编辑", "Safe edit")}</span>
              </Button>
              <Button
                variant="danger" size="sm"
                disabled={disabled || !selectedEntry}
                onClick={() => selectedEntry && openDeleteModal(selectedEntry)}
              >
                <Icon name="trash" className="sm" />
                <span>{t("删除", "Delete")}</span>
              </Button>
            </Toolbar>
            <Toolbar layout="inline">
              <Button
                variant="plain" size="sm"
                disabled={disabled}
                onClick={() => {
                  setNameInput("");
                  setModalError("");
                  setModal({ kind: "open_path" });
                }}
              >
                <Icon name="file" className="sm" />
                <span>{t("按路径打开", "Open path")}</span>
              </Button>
              <Button
                variant="plain" size="sm"
                disabled={disabled}
                title={t(
                  "查看并回滚本主机通过「安全编辑」或 AI 留存的文件修改备份",
                  "View and roll back file backups saved by Safe edit or AI on this host",
                )}
                onClick={() => setModal({ kind: "backups" })}
              >
                <Icon name="clock" className="sm" />
                <span>{t("修改备份", "Backups")}</span>
              </Button>
            </Toolbar>
          </Toolbar>

    </>
  );
}
