import { useState } from "react";
import { useUpdateStore } from "../../app/state/stores/updateStore";
import { useI18n } from "../../shared/i18n";
import { formatBytes } from "../../shared/lib/format";
import { Switch } from "../../shared/ui/Switch";

export function UpdatePanel({ close }: { close: () => void }) {
  const { t, locale } = useI18n();
  const s = useUpdateStore();
  const { info, busy, selected, error } = s;
  const [confirm, setConfirm] = useState("");
  const asset = info?.packages?.find((a) => a.name === selected);
  const ready = !!asset && info?.ready === selected;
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
    UPDATE_TIMEOUT: t("请求超时，请检查网络后重试。", "Request timed out. Check your connection and try again."),
    UPDATE_STORAGE: t(
      "无法读写更新文件，请检查磁盘空间和权限。",
      "Cannot access update files. Check disk space and permissions.",
    ),
    UPDATE_NO_CACHE: t("暂无本地更新记录，请联网检查。", "No cached release. Check for updates online."),
    UPDATE_STALE: t("安装包已失效，请重新检查更新。", "The package is no longer valid. Check for updates again."),
    UPDATE_CANCELLED: t("下载已取消。", "Download cancelled."),
  };
  const installHint = selected.endsWith(".dmg")
    ? t(
        "退出后将打开磁盘映像。请将 WingSH 拖到「应用程序」并替换旧版。",
        "After WingSH quits, drag it from the disk image into Applications and replace the old version.",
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

  return (
    <div className="sys-pane-shell">
      <div className="sys-pane">
        <div className="sys-pane-head">
          <h3>{t("软件更新", "Software Update")}</h3>
          <p className="footnote">
            {s.repo
              ? `GitHub Releases · ${s.repo}`
              : t(
                  "此构建未配置更新源和验签公钥，无法在线检查。",
                  "Online updates are unavailable. This build has no configured update source and verification key.",
                )}
          </p>
        </div>
        <div className="inset-group">
          <div className="inset-row">
            <div className="inset-row-text">
              <strong>WingSH {s.current}</strong>
              <div className="inset-sub" role="status">
                {busy === "check"
                  ? t("正在检查…", "Checking…")
                  : info && !info.version && s.checked === s.attempted
                    ? t("检查时已是最新版本", "Up to date at last check")
                    : t("当前版本", "Installed version")}
                {s.checked > 0 && ` · ${t("上次检查成功", "Last checked")} ${new Date(s.checked).toLocaleString(locale)}`}
              </div>
            </div>
            <button
              type="button"
              className="btn sm"
              disabled={!s.repo || !!busy}
              onClick={() => {
                setConfirm("");
                void s.check();
              }}
            >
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
        {info?.version && (
          <div className="inset-group">
            <div className="inset-block">
              <strong>
                {t("发现新版本", "Update available")} · WingSH {info.version}
              </strong>
              {info.notes && (
                <div className="update-notes" dir="auto">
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
                    <div className="inset-sub">
                      {formatBytes(asset.size)} ·{" "}
                      {ready ? t("校验通过", "Verified") : t("下载后校验 SHA-256", "SHA-256 verified after download")}
                    </div>
                  </div>
                  {busy === "download" ? (
                    <button type="button" className="btn sm" onClick={s.cancel}>
                      {t("取消下载", "Cancel Download")}
                    </button>
                  ) : ready ? (
                    confirm !== selected && (
                      <button
                        type="button"
                        className="btn primary sm"
                        disabled={!!busy}
                        onClick={() => setConfirm(selected)}
                      >
                        {t("安装更新", "Install Update")}
                      </button>
                    )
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
                {busy === "download" ? (
                  <div className="inset-block">
                    <progress
                      className="update-progress"
                      aria-label={t("下载进度", "Download progress")}
                      max={asset.size}
                      value={s.bytes}
                    />
                    <span className="inset-sub">
                      {formatBytes(s.bytes)} / {formatBytes(asset.size)}
                    </span>
                  </div>
                ) : ready && confirm === selected ? (
                  <div className="inset-block">
                    <span>{installHint}</span>
                    <span className="inset-sub">
                      {t("升级后可在「AI 接入」中检查 Skill 更新。", "Check for Skill updates in AI Setup after upgrading.")}
                    </span>
                    <div className="inline-actions">
                      <button type="button" className="btn" disabled={!!busy} onClick={() => setConfirm("")}>
                        {t("取消", "Cancel")}
                      </button>
                      <button
                        type="button"
                        className="btn primary"
                        disabled={!!busy}
                        onClick={() => {
                          setConfirm("");
                          void s.install();
                        }}
                      >
                        {t("退出并打开安装包", "Quit and Open Package")}
                      </button>
                    </div>
                  </div>
                ) : (
                  <div className="inset-row">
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
      </div>
      <div className="sys-pane-foot">
        <button type="button" className="btn" onClick={close}>
          {t("关闭", "Close")}
        </button>
      </div>
    </div>
  );
}
