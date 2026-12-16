import { useRef, useState } from "react";
import { openExternalURL } from "../../api";
import { useUpdateStore } from "../../app/state/stores/updateStore";
import appIcon from "../../shared/assets/wingsh-icon.svg";
import { useI18n } from "../../shared/i18n";
import { formatBytes } from "../../shared/lib/format";
import { Icon } from "../../shared/ui/Icon";
import { Switch } from "../../shared/ui/Switch";

function ProjectLinks({ repo }: { repo: string }) {
  const { t } = useI18n();
  const [failedURL, setFailedURL] = useState("");
  const links = [
    { path: "/releases", icon: "file", label: t("更新日志", "Release Notes") },
    { path: "/issues", icon: "message", label: t("问题反馈", "Report an Issue") },
    { path: "", icon: "star", label: t("点个 Star", "Star on GitHub") },
  ] as const;

  return (
    <div className="about-links" role="group" aria-label={t("GitHub 项目链接", "GitHub project links")}>
      {links.map(({ path, icon, label }) => {
        const url = `https://github.com/${repo}${path}` as const;
        return (
          <button
            key={path}
            type="button"
            className="btn sm plain"
            title={url}
            onClick={async () => {
              setFailedURL("");
              try {
                await openExternalURL(url);
              } catch {
                setFailedURL(url);
              }
            }}
          >
            <Icon name={icon} className={icon === "star" ? "about-star" : ""} />
            {label}
          </button>
        );
      })}
      {failedURL && (
        <div className="msg-error" role="alert">
          {t("无法打开浏览器，请复制链接手动访问。", "Couldn’t open the browser. Copy this link to open it manually.")}
          <span>{failedURL}</span>
        </div>
      )}
    </div>
  );
}

export function AboutPanel() {
  const { t, locale } = useI18n();
  const s = useUpdateStore();
  const { info, busy, selected, error } = s;
  const [confirm, setConfirm] = useState("");
  const restoreInstallFocus = useRef(false);
  const asset = info?.packages?.find((a) => a.name === selected);
  const ready = !!asset && info?.ready === selected;
  const checking = busy === "check";
  const upToDate = !checking && info && !info.version && s.checked === s.attempted;
  const updateLabel = t("在线更新", "Online Updates");
  const autoLabel = t("自动检查更新", "Automatically check for updates");
  const errors: Record<string, string> = {
    UPDATE_UNCONFIGURED: t("此构建无法使用在线更新。", "Online updates are disabled for this build."),
    UPDATE_ACTIVE: t(
      "请先关闭活动终端，等待文件传输和任务结束，再安装更新。",
      "Close active terminals and wait for transfers and jobs to finish before installing.",
    ),
    UPDATE_INVALID: t(
      "签名或文件校验失败，已阻止安装。请重新检查更新。",
      "Signature or file verification failed. Installation blocked. Check again.",
    ),
    UPDATE_BUSY: t("另一项操作正在进行，请稍后重试。", "Another operation is in progress. Try again later."),
    UPDATE_LOCATION: t(
      "请从可写入的应用程序文件夹中运行 WingSH。若无法写入，请手动安装新版。",
      "Run WingSH from a writable Applications folder, or install the new version manually.",
    ),
    UPDATE_PREPARE: t(
      "无法准备更新，当前版本未更改。请检查磁盘空间和安装权限后重试。",
      "Could not prepare the update. The current version is unchanged. Check disk space and permissions and try again.",
    ),
    UPDATE_TIMEOUT: t("请求超时，请检查网络后重试。", "Request timed out. Check your connection and try again."),
    UPDATE_STORAGE: t(
      "无法读写更新文件，请检查磁盘空间和权限。",
      "Cannot access update files. Check disk space and permissions.",
    ),
    UPDATE_NO_CACHE: t("暂无本地更新记录，请联网检查。", "No cached release. Check for updates online."),
    UPDATE_STALE: t("安装包已失效，请重新检查更新。", "The package is no longer valid. Check for updates again."),
    UPDATE_CANCELLED: t("下载已取消。", "Download cancelled."),
  };
  const restart = selected.endsWith(".dmg");
  const installHint = restart
    ? t(
        "WingSH 将在当前位置安装更新，然后自动重新启动。",
        "WingSH will install the update in place and restart automatically.",
      )
    : selected.endsWith(".AppImage")
      ? t(
          "退出后将打开文件夹。请将 AppImage 移到安装位置，并赋予执行权限。",
          "The folder will open after quitting. Move the AppImage to its destination and make it executable.",
        )
      : t(
          "WingSH 将退出，请按系统安装程序的提示完成更新。",
          "WingSH will quit. Follow the system installer to finish updating.",
        );

  if (ready && confirm === selected) {
    return <div className="sys-pane-shell" key="install-confirmation">
      <div className="sys-pane update-pane">
        <div className="sys-pane-head update-heading">
          <img src={appIcon} width="38" height="38" alt="" />
          <div>
            <h3>{t("准备安装更新", "Ready to install")}</h3>
            <p className="footnote num">WingSH {s.current} → {info.version}</p>
          </div>
        </div>
        <div className="inset-group">
          <div className="inset-row">
            <div className="inset-row-text">
              {asset.name}
              <div className="inset-sub num">{formatBytes(asset.size)}</div>
            </div>
            <span className="update-verified"><Icon name="shield" />{t("校验通过", "Verified")}</span>
          </div>
          <div className="inset-block">
            {installHint}
            <p className="footnote">{t("升级后可在「AI 接入」中检查 Skill 更新。", "Check for Skill updates in AI Setup after upgrading.")}</p>
          </div>
        </div>
      </div>
      <div className="sys-pane-foot">
        <button type="button" className="btn" autoFocus disabled={!!busy} onClick={() => {
          restoreInstallFocus.current = true;
          setConfirm("");
        }}>{t("取消", "Cancel")}</button>
        <button type="button" className="btn primary" disabled={!!busy} onClick={() => {
          setConfirm("");
          void s.install();
        }}>{restart ? t("立即更新并重启", "Update and Restart") : t("退出并打开安装包", "Quit and Open Package")}</button>
      </div>
    </div>;
  }

  return (
    <div className="sys-pane-shell">
      <div className="sys-pane update-pane about-pane">
        <header className="about-product">
          <img src={appIcon} width="72" height="72" alt="" />
          <h3>WingSH</h3>
          <p className="footnote num">{t("版本 {version}", "Version {version}", { version: s.current })}</p>
        </header>
        <div className="inset-group" role="group" aria-label={updateLabel}>
          <div className="inset-row">
            <div className="inset-row-text" role="status">
              {upToDate ? (
                <span className="update-verified"><Icon name="check" />{t("检查时已是最新版本", "Up to date at last check")}</span>
              ) : checking ? t("正在检查…", "Checking…") : updateLabel}
              <div className="inset-sub num">
                {!s.repo
                  ? t("此版本未启用在线更新，可在「更新日志」中下载新版。", "Online updates are disabled. Download updates from Release Notes.")
                  : s.checked > 0
                    ? t("上次检查成功 {time}", "Last checked {time}", {
                        time: new Date(s.checked).toLocaleString(locale, { dateStyle: "short", timeStyle: "short" }),
                      })
                    : <>GitHub Releases · {s.repo}</>}
              </div>
            </div>
            <button
              type="button"
              className={s.repo && !info?.version ? "btn primary sm" : "btn sm"}
              disabled={!s.repo || !!busy}
              onClick={() => {
                setConfirm("");
                void s.check();
              }}
            >
              <Icon name="refresh" className={checking ? "sm update-checking" : "sm"} />
              {t("检查更新", "Check for Updates")}
            </button>
          </div>
          <div className="inset-row">
            <div className="inset-row-text">
              {autoLabel}
              <div className="inset-sub">
                {t("每天检查一次。仅在你确认后下载安装包。", "Checks once a day. Downloads only when you choose to.")}
              </div>
            </div>
            <Switch
              checked={!!s.repo && s.auto}
              disabled={!s.repo}
              label={autoLabel}
              onChange={(auto) => s.save({ auto })}
            />
          </div>
        </div>
        {s.storageError && (
          <div className="msg-warn" role="alert">
            {t("无法保存更新偏好，请检查本地存储。", "Cannot save preferences. Check local storage.")}
          </div>
        )}
        {!error && !busy && s.attempted > s.checked && (
          <div className="msg-warn" role="status">
            {t("上次检查未完成，请手动重试。", "The last check did not complete. Try checking again.")}
          </div>
        )}
        {error && (
          <div className={error === "UPDATE_CANCELLED" ? "footnote" : "msg-error"} role="alert">
            {errors[error] ??
              t("更新失败，请检查网络和发布文件。", "Update failed. Check the network and release assets.") + ` (${error})`}
          </div>
        )}
        {info?.version && !checking && (
          <div className="inset-group">
            <div className="inset-block">
              <strong className="update-release-title" role="status">
                <Icon name="download" />{t("发现新版本", "Update available")} · WingSH {info.version}
              </strong>
              {info.notes && (
                <div className="update-notes" dir="auto" role="region" aria-label={t("更新说明", "Release notes")} tabIndex={0}>
                  {info.notes}
                </div>
              )}
            </div>
            {!asset ? (
              <div className="inset-block">
                {t(
                  "此版本尚无适用于当前系统和架构的安装包。",
                  "No package for your system and architecture is available yet.",
                )}
              </div>
            ) : (
              <>
                <div className="inset-row">
                  <div className="inset-row-text">
                    {(info.packages?.length ?? 0) > 1 ? (
                      <select
                        className="native-input"
                        aria-label={t("安装包", "Package")}
                        disabled={!!busy}
                        value={selected}
                        onChange={(e) => {
                          setConfirm("");
                          s.select(e.target.value);
                        }}
                      >
                        {info.packages?.map((a) => (
                          <option key={a.name}>{a.name}</option>
                        ))}
                      </select>
                    ) : (
                      asset.name
                    )}
                    {busy === "download" ? (
                      <div className="update-download">
                        <progress
                          className="update-progress"
                          aria-label={t("下载进度", "Download progress")}
                          max={asset.size}
                          value={s.bytes}
                        />
                        <div className="inset-sub num">
                          <span>{formatBytes(s.bytes)} / {formatBytes(asset.size)}</span>
                          <span>{Math.min(100, Math.floor(s.bytes * 100 / asset.size))}%</span>
                        </div>
                      </div>
                    ) : (
                      <div className="inset-sub update-status num" role="status">
                        <span>{formatBytes(asset.size)}</span>
                        {ready ? (
                          <span className="update-verified"><Icon name="shield" className="sm" />{t("校验通过", "Verified")}</span>
                        ) : t("下载后校验 SHA-256", "SHA-256 verified after download")}
                      </div>
                    )}
                  </div>
                  {busy === "download" ? (
                    <button type="button" className="btn sm" onClick={s.cancel}>
                      {t("取消下载", "Cancel Download")}
                    </button>
                  ) : ready ? (
                    <button
                      type="button"
                      className="btn primary sm"
                      disabled={!!busy}
                      ref={(button) => {
                        if (button && restoreInstallFocus.current) {
                          restoreInstallFocus.current = false;
                          button.focus();
                        }
                      }}
                      onClick={() => setConfirm(selected)}
                    >
                      {busy === "install" ? t("正在准备更新…", "Preparing update…") : t("安装更新", "Install Update")}
                    </button>
                  ) : (
                    <button type="button" className="btn primary sm" disabled={!!busy} onClick={() => void s.download()}>
                      {t("下载更新", "Download Update")}
                    </button>
                  )}
                </div>
                {info.damaged && !ready && (
                  <div className="inset-block msg-warn">
                    {t("本地安装包校验失败，请重新下载。", "Cached package failed verification. Download it again.")}
                  </div>
                )}
                {busy !== "download" && (
                  <div className="inset-row update-reminders">
                    {s.skipped === info.version || s.later === info.version ? (
                      <>
                        <span className="inset-sub">
                          {s.skipped === info.version
                            ? t("已跳过此版本", "Version skipped")
                            : t("明天再提醒", "Reminder set for tomorrow")}
                        </span>
                        <button
                          type="button"
                          className="btn plain sm"
                          disabled={!!busy}
                          onClick={() => s.save({ skipped: "", later: "", until: 0 })}
                        >
                          {t("恢复提醒", "Restore Reminders")}
                        </button>
                      </>
                    ) : (
                      <>
                        <button
                          type="button"
                          className="btn plain sm"
                          disabled={!!busy}
                          onClick={() => s.save({ skipped: info.version })}
                        >
                          {t("跳过此版本", "Skip This Version")}
                        </button>
                        <button
                          type="button"
                          className="btn plain sm"
                          disabled={!!busy}
                          onClick={() => s.save({ later: info.version, until: Date.now() + 86400000 })}
                        >
                          {t("稍后提醒", "Remind Me Later")}
                        </button>
                      </>
                    )}
                  </div>
                )}
              </>
            )}
          </div>
        )}
        <footer className="about-footer">
          <ProjectLinks repo={s.repo || "recardo520/WingSH"} />
          <p className="footnote">© 2026 WingSH contributors · GPL-3.0-only</p>
        </footer>
      </div>
    </div>
  );
}
