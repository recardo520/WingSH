import { ButtonBase, IconButton } from "../../shared/ui/Controls";
import * as ContextMenu from "@radix-ui/react-context-menu";
import { useI18n } from "../../shared/i18n";
import { ActionMenu } from "../../shared/ui/ActionMenu";
import { Icon } from "../../shared/ui/Icon";
import { isDownloadableFile, safeEditEligibility } from "./format";
import { formatBytes, formatModTime } from "../../shared/lib/format";

import { SFTPEntryIcon } from "./SFTPEntryIcon";
import type { SFTPBrowserModel } from "./useSFTPBrowser";

type SFTPFileTableProps = {
  model: Pick<SFTPBrowserModel,
    | "hasPendingDrop"
    | "currentPath"
    | "entries"
    | "loading"
    | "selectedPath"
    | "setSelectedPath"
    | "filter"
    | "sortKey"
    | "sortDir"
    | "modal"
    | "activeConflict"
    | "visibleEntries"
    | "toggleSort"
    | "handleDownload"
    | "openSafeEdit"
    | "openEntry"
    | "renderMenuItems"
    | "host"
    | "connectionID"
    | "visible"
    | "disabled"
  >;
};

export function SFTPFileTable({ model }: SFTPFileTableProps) {
 const { t } = useI18n();
 const {
    hasPendingDrop,
    currentPath,
    entries,
    loading,
    selectedPath,
    setSelectedPath,
    filter,
    sortKey,
    sortDir,
    modal,
    activeConflict,
    visibleEntries,
    toggleSort,
    handleDownload,
    openSafeEdit,
    openEntry,
    renderMenuItems,
    host,
    connectionID,
    visible,
    disabled,
  } = model;
  const sortIndicator = (
    <>
      <Icon name={sortDir === "asc" ? "arrowUp" : "arrowDown"} className="sm" />
      <span className="sr-only">{sortDir === "asc" ? t("升序", "Ascending") : t("降序", "Descending")}</span>
    </>
  );

  return (
    <>
          {/* File table (strictly scoped Wails v3 native drop target when visible & unobstructed) */}
          <div
            className="sftp-table-wrap"
            {...(visible &&
            connectionID &&
            currentPath &&
            !disabled &&
            !modal &&
            !activeConflict &&
            !hasPendingDrop
              ? {
                  "data-file-drop-target": "sftp-dir",
                  "data-sftp-host-id": host.id,
                  "data-sftp-connection-id": connectionID,
                  "data-sftp-remote-dir": currentPath,
                }
              : {})}
          >
            <div className="sftp-drop-overlay" aria-hidden="true">
              <div className="sftp-drop-overlay-card">
                <Icon name="upload" />
                <strong>{t("释放以上传文件或文件夹", "Drop to upload files or folders")}</strong>
                <span className="mono">{host.name} · {currentPath}</span>
              </div>
            </div>
            <div className="sftp-table-head" role="row">
              <ButtonBase
                className="sftp-th col-name"
                onClick={() => toggleSort("name")}
              >
                {t("名称", "Name")} {sortKey === "name" && sortIndicator}
              </ButtonBase>
              <ButtonBase
                className="sftp-th col-size"
                onClick={() => toggleSort("size")}
              >
                {t("大小", "Size")} {sortKey === "size" && sortIndicator}
              </ButtonBase>
              <ButtonBase
                className="sftp-th col-mtime"
                onClick={() => toggleSort("mod_time")}
              >
                {t("修改时间", "Modified")} {sortKey === "mod_time" && sortIndicator}
              </ButtonBase>
              <ButtonBase
                className="sftp-th col-mode"
                onClick={() => toggleSort("mode")}
              >
                {t("权限", "Permissions")} {sortKey === "mode" && sortIndicator}
              </ButtonBase>
              <span className="sftp-th col-ops">{t("操作", "Actions")}</span>
            </div>

            <div className="sftp-table-body" role="rowgroup">
              {loading && entries.length === 0 ? (
                <div className="sftp-empty muted" role="status">
                  {t("正在读取远端目录…", "Loading remote directory…")}
                </div>
              ) : visibleEntries.length === 0 ? (
                <div className="sftp-empty muted">
                  <span className="empty-icon"><Icon name={filter.trim() ? "search" : "folderOpen"} /></span>
                  {filter.trim()
                    ? t("没有匹配当前过滤条件的文件", "No files match the current filter")
                    : t("当前目录为空", "Directory is empty")}
                </div>
              ) : (
                visibleEntries.map((entry) => {
                  const selected = selectedPath === entry.path;
                  const safeCheck = safeEditEligibility(entry);
                  return (
                    <ContextMenu.Root key={entry.path}>
                      <ContextMenu.Trigger asChild>
                        <div
                          role="row"
                          tabIndex={0}
                          aria-selected={selected}
                          className={`sftp-row ${selected ? "selected" : ""}`}
                          onClick={() => setSelectedPath(entry.path)}
                          onDoubleClick={() => openEntry(entry)}
                          onKeyDown={(e) => {
                            if (e.key === "Enter") {
                              e.preventDefault();
                              openEntry(entry);
                            }
                          }}
                        >
                          <div className="sftp-cell col-name">
                            <SFTPEntryIcon entry={entry} />
                            <span className="sftp-entry-name" title={entry.path}>
                              {entry.name}
                            </span>
                            {entry.type === "symlink" && (
                              <span
                                className={`sftp-link-target mono ${entry.target_type === "broken" ? "broken" : ""}`}
                                title={
                                  entry.target
                                    ? t("指向 {target}", "Points to {target}", {
                                        target: entry.target,
                                      })
                                    : t("符号链接", "Symlink")
                                }
                              >
                                → {entry.target || "?"}
                                {entry.target_type === "broken"
                                  ? t(" (失效)", " (broken)")
                                  : ""}
                              </span>
                            )}
                          </div>
                          <div className="sftp-cell col-size num">
                            {entry.type === "dir" ? "—" : formatBytes(entry.size)}
                          </div>
                          <div className="sftp-cell col-mtime num">
                            {formatModTime(entry.mod_time)}
                          </div>
                          <div
                            className="sftp-cell col-mode mono"
                            title={entry.perm_text}
                          >
                            {entry.mode_text}
                          </div>
                          <div
                            className="sftp-cell col-ops"
                            onClick={(e) => e.stopPropagation()}
                            onDoubleClick={(e) => e.stopPropagation()}
                          >
                            {(entry.type === "dir" || isDownloadableFile(entry)) && (
                              <IconButton
                                aria-label={t("下载 {name}", "Download {name}", {
                                  name: entry.name,
                                })}
                                title={
                                  entry.type === "dir"
                                    ? t("下载整个文件夹到本地", "Download folder to local")
                                    : t("下载到本地", "Download to local")
                                }
                                onClick={() => void handleDownload(entry)}
                              >
                                <Icon name="download" className="sm" />
                              </IconButton>
                            )}
                            {entry.type === "file" && (
                              <IconButton
                                aria-label={t("安全编辑 {name}", "Safe edit {name}", {
                                  name: entry.name,
                                })}
                                title={
                                  safeCheck.ok
                                    ? t("安全编辑", "Safe edit")
                                    : safeCheck.reason
                                }
                                disabled={!safeCheck.ok}
                                onClick={() => openSafeEdit(entry)}
                              >
                                <Icon name="edit" className="sm" />
                              </IconButton>
                            )}
                            <ActionMenu
                              label={t("{name} 更多操作", "More actions for {name}", {
                                name: entry.name,
                              })}
                              items={renderMenuItems(entry)}
                            />
                          </div>
                        </div>
                      </ContextMenu.Trigger>
                      <ContextMenu.Portal>
                        <ContextMenu.Content className="popover-menu radix-popover-surface">
                          {renderMenuItems(entry).map((item) => (
                            <ContextMenu.Item
                              key={item.label}
                              className="popover-item"
                              disabled={item.disabled}
                              onSelect={item.onSelect}
                            >
                              {item.label}
                            </ContextMenu.Item>
                          ))}
                        </ContextMenu.Content>
                      </ContextMenu.Portal>
                    </ContextMenu.Root>
                  );
                })
              )}
            </div>
          </div>
    </>
  );
}
