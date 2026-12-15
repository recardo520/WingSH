import { useState } from "react";
import { desktopCall, errorText, isMac, isWindows } from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { Modal } from "../../shared/ui/Modal";
import { renderMessage, useI18n, type LanguageMode } from "../../shared/i18n";
import {
  DEFAULT_TERM_FONT_SIZE,
  MAX_TERM_FONT_SIZE,
  MIN_TERM_FONT_SIZE,
  useCoreActions,
  useFeedbackStore,
  usePreferencesStore,
} from "../../app/state/coreStore";
import {
  clearScopeGuards,
  getScopeGuardStatus,
  hasActiveDirtyGuards,
  useScopeBusy,
} from "../../app/state/stores/dirtyGuardStore";
import { SSHImport } from "../hosts/SSHImport";
import { showUpdate, useUpdateStore } from "../../app/state/stores/updateStore";
import { UpdatePanel } from "./UpdatePanel";
import { useOnboardingStore } from "../onboarding/onboardingStore";
import type { TourKind } from "../onboarding/content";
import { OutputLogSettings } from "../output/OutputLogSettings";

export type SettingsTab = "general" | "ssh-import" | "updates";

export function SettingsSheet({
  initialTab = "general",
  close,
}: {
  initialTab?: SettingsTab;
  close: () => void;
}) {
  const updateAvailable = useUpdateStore(showUpdate);
  const notificationsBusy = useFeedbackStore((s) => s.busyKeys.has("notifications"));
  const notificationNotice = useFeedbackStore((s) => s.notificationNotice);
  const notificationError = useFeedbackStore((s) => s.notificationError);
  const notificationsEnabled = useFeedbackStore((s) => s.notificationsEnabled);
  const { enableNotifications } = useCoreActions();
  const termFontSize = usePreferencesStore((s) => s.termFontSize);
  const adjustTermFontSize = usePreferencesStore((s) => s.adjustTermFontSize);
  const themeMode = usePreferencesStore((s) => s.themeMode);
  const setThemeMode = usePreferencesStore((s) => s.setThemeMode);
  const { t, locale, languageMode, setLanguageMode } = useI18n();

  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [uninstallBusy, setUninstallBusy] = useState(false);
  const [uninstallError, setUninstallError] = useState("");
  const [tourError, setTourError] = useState("");
  const scopeBusy = useScopeBusy("settings");
  const onboardingError = useOnboardingStore(s => s.error);
  const [pendingAction, setPendingAction] = useState<
    null | { type: "close" } | { type: "tab"; next: SettingsTab } | { type: "tour"; kind: TourKind }
  >(null);

  const requestClose = () => {
    const guard = getScopeGuardStatus("settings");
    if (guard.busy) return;
    if (guard.dirty) {
      setPendingAction({ type: "close" });
      return;
    }
    close();
  };

  const requestTab = (next: SettingsTab) => {
    const guard = getScopeGuardStatus("settings");
    if (next === tab || guard.busy) return;
    if (guard.dirty) {
      setPendingAction({ type: "tab", next });
      return;
    }
    clearScopeGuards("settings");
    setPendingAction(null);
    setTab(next);
  };

  const launchTour = (kind: TourKind) => {
    if (hasActiveDirtyGuards()) {
      setTourError(t("请先保存或放弃正在编辑的内容，再打开引导。", "Save or discard your current edits before starting the tour."));
      return;
    }
    setTourError("");
    close();
    useOnboardingStore.getState().open(kind);
  };

  const requestTour = (kind: TourKind) => {
    const guard = getScopeGuardStatus("settings");
    if (guard.busy) return;
    if (guard.dirty) { setPendingAction({ type: "tour", kind }); return; }
    launchTour(kind);
  };

  const confirmDiscard = () => {
    const action = pendingAction;
    setPendingAction(null);
    clearScopeGuards("settings");
    if (!action || action.type === "close") {
      close();
    } else if (action.type === "tour") {
      launchTour(action.kind);
    } else {
      setTab(action.next);
    }
  };

  const mod = isMac ? "⌘" : "Ctrl+";

  const requestUninstall = async () => {
    if (uninstallBusy) return;
    setUninstallBusy(true);
    setUninstallError("");
    try {
      await desktopCall("RequestUninstall");
    } catch (error) {
      setUninstallError(errorText(error));
    } finally {
      setUninstallBusy(false);
    }
  };

  return (
    <Modal title={t("设置", "Settings")} close={requestClose} size="lg">
      <div className="sys-settings">
        <nav className="sys-nav" aria-label={t("设置分类", "Settings sections")}>
          <button
            type="button"
            className={`srow ${tab === "general" ? "active" : ""}`}
            onClick={() => requestTab("general")}
          >
            <Icon name="settings" className="sm" />
            <span className="srow-label">{t("通用与快捷键", "General & Shortcuts")}</span>
          </button>
          <button type="button" className={`srow ${tab === "ssh-import" ? "active" : ""}`} onClick={() => requestTab("ssh-import")}>
            <Icon name="terminal" className="sm" /><span className="srow-label">{t("主机导入与导出", "Host Import & Export")}</span>
          </button>
          <button type="button" className={`srow ${tab === "updates" ? "active" : ""}`} onClick={() => requestTab("updates")}>
            <Icon name="download" className="sm" /><span className="srow-label">{t("软件更新", "Software Update")}</span>
            {updateAvailable && <span className="update-dot" aria-hidden="true" />}
          </button>
        </nav>

        {tab === "updates" && <UpdatePanel close={requestClose} />}

        {tab === "general" && (
          <div className="sys-pane-shell">
            <div className="sys-pane">
              <div className="sys-pane-head">
                <h3>{t("通用与快捷键", "General & Shortcuts")}</h3>
                <p className="footnote">
                  {t(
                    "调整语言、外观、系统通知、默认终端字号并查阅全局键盘快捷键。",
                    "Adjust language, appearance, notifications, default terminal font size, and global keyboard shortcuts.",
                  )}
                </p>
              </div>

              <div className="inset-group">
                <div className="inset-row">
                  <div className="inset-row-text">
                    <div>{t("界面语言", "Language")}</div>
                    <div className="inset-sub">
                      {t(
                        "跟随系统语言自动切换，或手动固定为简体中文 / English",
                        "Follow system language automatically, or switch manually between 简体中文 and English.",
                      )}
                    </div>
                  </div>
                  <div className="seg" role="radiogroup" aria-label={t("界面语言", "Language")}>
                    {(
                      [
                        ["system", t("跟随系统", "System")],
                        ["zh-CN", "简体中文"],
                        ["en", "English"],
                      ] as ReadonlyArray<readonly [LanguageMode, string]>
                    ).map(([val, label]) => (
                      <button
                        key={val}
                        type="button"
                        role="radio"
                        aria-checked={languageMode === val}
                        className={languageMode === val ? "active" : ""}
                        onClick={() => setLanguageMode(val)}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="inset-row">
                  <div className="inset-row-text">
                    <div>{t("外观主题", "Appearance")}</div>
                    <div className="inset-sub">
                      {t(
                        "跟随系统外观自动切换，或手动固定为浅色 / 暗色界面与终端配色",
                        "Follow system appearance automatically, or force Light or Dark UI and terminal themes.",
                      )}
                    </div>
                  </div>
                  <div className="seg" role="radiogroup" aria-label={t("外观主题", "Appearance")}>
                    {(
                      [
                        ["system", t("跟随系统", "System")],
                        ["light", t("浅色", "Light")],
                        ["dark", t("暗色", "Dark")],
                      ] as const
                    ).map(([val, label]) => (
                      <button
                        key={val}
                        type="button"
                        role="radio"
                        aria-checked={themeMode === val}
                        className={themeMode === val ? "active" : ""}
                        onClick={() => setThemeMode(val)}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="inset-row">
                  <div className="inset-row-text">
                    <div>{t("使用引导", "Getting started")}</div>
                    <div className="inset-sub">{t("重新了解核心功能，或查看当前版本的新功能入口。", "Revisit the essentials or see what changed in this version.")}</div>
                    {tourError && <div className="msg-warn" role="alert">{tourError}</div>}
                    {onboardingError && <div className="msg-warn">{t("无法读取引导记录，自动引导已暂停：", "Tour preferences could not be read; automatic tours are paused: ")}{onboardingError}</div>}
                  </div>
                  <div className="inline-actions">
                    <button type="button" className="btn sm" disabled={scopeBusy} onClick={() => requestTour("intro")}>{t("重新查看使用引导", "Replay quick tour")}</button>
                    <button type="button" className="btn sm" disabled={scopeBusy} onClick={() => requestTour("release")}>{t("本版本更新", "What's new")}</button>
                  </div>
                </div>

                <div className="inset-row">
                  <div className="inset-row-text">
                    <div>{t("系统审批与断线通知", "Approval & disconnect notifications")}</div>
                    <div className="inset-sub">
                      {notificationError
                        ? renderMessage(notificationError, locale)
                        : notificationNotice
                          ? renderMessage(notificationNotice, locale)
                          : notificationsEnabled
                            ? t(
                                "已授予系统通知权限，新审批申请会通过系统通知提醒。",
                                "System notification permission granted. New approval requests will trigger OS notifications.",
                              )
                            : t(
                                "允许 WingSH 在后台向你发送待审批任务提醒。",
                                "Allow WingSH to send background notifications for pending approvals.",
                              )}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="btn sm"
                    disabled={notificationsBusy}
                    onClick={() => void enableNotifications()}
                  >
                    <Icon name="bell" className="sm" />
                    <span>
                      {notificationsEnabled
                        ? t("重新检查权限", "Re-check permission")
                        : t("开启系统通知", "Enable notifications")}
                    </span>
                  </button>
                </div>

                <div className="inset-row">
                  <div className="inset-row-text">
                    <div>{t("交互终端字号", "Terminal font size")}</div>
                    <div className="inset-sub">
                      {t(
                        "全局应用于所有交互终端标签页（也可在终端内按 {mod}+ / {mod}- 缩放）",
                        "Applied to all interactive terminals (you can also zoom with {mod}+ / {mod}- inside a terminal).",
                        { mod },
                      )}
                    </div>
                  </div>
                  <div className="inline-actions">
                    <button
                      type="button"
                      className="btn sm"
                      disabled={termFontSize <= MIN_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(termFontSize - 1)}
                    >
                      A-
                    </button>
                    <span
                      className="mono num"
                      style={{ minWidth: "36px", textAlign: "center" }}
                    >
                      {termFontSize}
                    </span>
                    <button
                      type="button"
                      className="btn sm"
                      disabled={termFontSize >= MAX_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(termFontSize + 1)}
                    >
                      A+
                    </button>
                    <button
                      type="button"
                      className="link-btn subtle"
                      disabled={termFontSize === DEFAULT_TERM_FONT_SIZE}
                      onClick={() => adjustTermFontSize(DEFAULT_TERM_FONT_SIZE)}
                    >
                      {t("重置", "Reset")}
                    </button>
                  </div>
                </div>
              </div>

              <OutputLogSettings />

              <div className="inset-group">
                <div className="inset-row">
                  <span>{t("命令面板（快速跳转与操作）", "Command palette (quick jump & actions)")}</span>
                  <kbd>{isMac ? "⌘K" : "Ctrl+Shift+K"}</kbd>
                </div>
                <div className="inset-row">
                  <span>{t("折叠 / 展开左侧栏", "Toggle left sidebar")}</span>
                  <kbd>{isMac ? "⌘B" : "Ctrl+Shift+B"}</kbd>
                </div>
                <div className="inset-row">
                  <span>{t("切换 AI 审批抽屉", "Toggle AI approval drawer")}</span>
                  <kbd>{isMac ? "⌘⇧A" : "Ctrl+Shift+A"}</kbd>
                </div>
                <div className="inset-row">
                  <span>{t("切换右侧会话与主机检查器", "Toggle right session & host inspector")}</span>
                  <kbd>{isMac ? "⌘I" : "Ctrl+Shift+I"}</kbd>
                </div>
                <div className="inset-row">
                  <span>{t("新建终端", "New terminal")}</span>
                  <kbd>{isMac ? "⌘T" : "Ctrl+Shift+T"}</kbd>
                </div>
                <div className="inset-row">
                  <span>{t("关闭当前终端或会话标签", "Close current terminal or session tab")}</span>
                  <kbd>{isMac ? "⌘W" : "Ctrl+Shift+W"}</kbd>
                </div>
                <div className="inset-row">
                  <span>{t("切换已打开会话（第 1–9 个 / 左右切换）", "Switch open sessions (1–9 / previous & next)")}</span>
                  <span className="inline-actions">
                    <kbd>{isMac ? "⌘1–9" : "Alt+1–9"}</kbd>
                    <kbd>{isMac ? "⌘⇧[ / ]" : "Ctrl+PgUp / PgDn"}</kbd>
                  </span>
                </div>
                <div className="inset-row">
                  <span>{t("切换当前主机内终端", "Switch terminals within current host")}</span>
                  <kbd>{isMac ? "⌘⌥← / →" : "Alt+Shift+[ / ]"}</kbd>
                </div>
                <div className="inset-row">
                  <span>{t("打开设置", "Open Settings")}</span>
                  <kbd>{isMac ? "⌘," : "Ctrl+,"}</kbd>
                </div>
                <div className="inset-row">
                  <span>{t("终端内查找", "Find in terminal")}</span>
                  <kbd>{isMac ? "⌘F" : "Ctrl+Shift+F"}</kbd>
                </div>
              </div>

              {isWindows && (
                <div className="inset-group">
                  <div className="inset-row">
                    <div className="inset-row-text">
                      <div>{t("WingSH 应用", "WingSH application")}</div>
                      <div className="inset-sub">
                        {t(
                          "打开 Windows 卸载向导并移除程序文件与快捷方式；主机、凭据、配置和 Skill 会保留。",
                          "Open the Windows uninstaller to remove program files and shortcuts. Hosts, credentials, settings, and Skills are kept.",
                        )}
                      </div>
                    </div>
                    <button
                      type="button"
                      className="btn plain sm danger"
                      disabled={uninstallBusy || scopeBusy}
                      onClick={() => void requestUninstall()}
                    >
                      <Icon name="trash" className="sm" />
                      <span>{uninstallBusy ? t("正在打开…", "Opening…") : t("卸载 WingSH", "Uninstall WingSH")}</span>
                    </button>
                  </div>
                  {uninstallError && <p className="msg-error" role="alert">{uninstallError}</p>}
                </div>
              )}
            </div>
            <div className="sys-pane-foot">
              <button type="button" className="btn" onClick={requestClose}>
                {t("关闭", "Close")}
              </button>
            </div>
          </div>
        )}

        {tab === "ssh-import" && <div className="sys-pane-shell">
          <div className="sys-pane"><SSHImport guardScope="settings" /></div>
          <div className="sys-pane-foot"><button type="button" className="btn" disabled={scopeBusy} onClick={requestClose}>{t("关闭", "Close")}</button></div>
        </div>}
      </div>
        {pendingAction && <div className="inset-block msg-warn" role="alert"><p>{t("尚有未提交的配置选择，是否放弃？", "You have uncommitted selections. Discard them?")}</p><div className="inline-actions"><button type="button" className="btn danger" onClick={confirmDiscard}>{t("放弃并继续", "Discard & continue")}</button><button type="button" className="btn" onClick={() => setPendingAction(null)}>{t("继续编辑", "Keep editing")}</button></div></div>}
    </Modal>
  );
}
