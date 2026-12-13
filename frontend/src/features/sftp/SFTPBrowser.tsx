import { formatDateLocale, useI18n } from "../../shared/i18n";
import { EmptyState } from "../../shared/ui/EmptyState";
import { Icon } from "../../shared/ui/Icon";
import { SFTPTransferDrawer } from "./SFTPTransferDrawer";

import { useSFTPBrowser, type SFTPBrowserProps } from "./useSFTPBrowser";
import { SFTPToolbar } from "./SFTPToolbar";
import { SFTPFileTable } from "./SFTPFileTable";
import { SFTPBrowserDialogs } from "./SFTPBrowserDialogs";

export function SFTPBrowser(props: SFTPBrowserProps) {
  const { t, locale } = useI18n();
  const model = useSFTPBrowser(props);
  const {
    connectHost,
    transfers,
    currentPath,
    entries,
    truncated,
    totalSeen,
    error,
    setError,
    setActiveConflictId,
    loadDirectory,
    host,
    connectionID,
    connState,
  } = model;
  return (
    <div
      className="sftp-shell"
      aria-label={t("{name} SFTP 文件管理器", "{name} SFTP file browser", {
        name: host.name,
      })}
    >
      {!connectionID ? (
        <div className="sftp-disconnected">
          <EmptyState
            icon="folder"
            title={t("连接主机以浏览远端文件", "Connect to browse remote files")}
            action={
              <button
                type="button"
                className="btn primary"
                disabled={connState === "connecting"}
                onClick={() => void connectHost(host, { autoOpenTerminal: false })}
              >
                <Icon name="connect" className="sm" />
                <span>
                  {connState === "connecting"
                    ? t("正在连接…", "Connecting…")
                    : t("连接主机", "Connect")}
                </span>
              </button>
            }
          >
            {t(
              "连接主机后即可浏览、上传和下载远端文件。",
              "Connect to the host to browse, upload, and download remote files.",
            )}
          </EmptyState>
        </div>
      ) : (
        <>
          <SFTPToolbar model={model} />
          {error && (
            <div className="sftp-banner-wrap">
              <div className="msg-error sftp-error-banner" role="alert">
                <span>{error}</span>
                <button
                  type="button"
                  className="tb-icon"
                  aria-label={t("关闭错误提示", "Dismiss error")}
                  onClick={() => setError("")}
                >
                  <Icon name="close" className="sm" />
                </button>
              </div>
            </div>
          )}

          {truncated && (
            <div className="sftp-banner-wrap">
              <div className="msg-warn" role="status">
                {t(
                  "当前目录共检测到 {total} 项，已截断仅显示前 {shown} 项；可通过上方路径栏直接跳转子目录。",
                  "Detected {total} items in this directory; showing the first {shown}. Use the path bar above to jump to a subdirectory.",
                  {
                    total: totalSeen.toLocaleString(formatDateLocale(locale)),
                    shown: entries.length.toLocaleString(formatDateLocale(locale)),
                  },
                )}
              </div>
            </div>
          )}

          <SFTPFileTable model={model} />

        </>
      )}

      {/* Bottom collapsible transfer queue */}
      <SFTPTransferDrawer
        hostID={host.id}
        transfers={transfers}
        onSelectConflict={(t) => setActiveConflictId(t.id)}
        onRefreshDir={() => {
          if (connectionID && currentPath) {
            void loadDirectory(currentPath, { pushHistory: false, silent: true });
          }
        }}
      />

      <SFTPBrowserDialogs model={model} />

    </div>
  );
}
