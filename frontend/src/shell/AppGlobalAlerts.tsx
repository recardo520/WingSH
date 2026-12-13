import { Icon } from "../shared/ui/Icon";
import { renderMessage, translateBackendText, useI18n } from "../shared/i18n";
import {
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
} from "../app/state/coreStore";

export function AppGlobalAlerts() {
  const { t, locale } = useI18n();
  const snapshotError = useCoreDataStore((s) => s.snapshotError);
  const terminalListError = useCoreDataStore((s) => s.terminalListError);
  const storageError = useCoreDataStore((s) => s.snapshot?.storage_error);
  const sleepError = useCoreDataStore((s) => s.snapshot?.sleep_error);
  const pruneError = useCoreDataStore((s) => s.snapshot?.prune_error);
  const { refresh, enableNotifications } = useCoreActions();

  const error = useFeedbackStore((s) => s.error);
  const nativeLanguageError = useFeedbackStore((s) => s.nativeLanguageError);
  const nativeLanguageSyncing = useFeedbackStore((s) => s.nativeLanguageSyncing);
  const retryNativeLanguageSync = useFeedbackStore((s) => s.retryNativeLanguageSync);
  const setError = useFeedbackStore((s) => s.setError);
  const notificationNotice = useFeedbackStore((s) => s.notificationNotice);
  const notificationError = useFeedbackStore((s) => s.notificationError);
  const dismissedNotice = useFeedbackStore((s) => s.dismissedNotice);
  const dismissNotice = useFeedbackStore((s) => s.dismissNotice);
  const notificationsBusy = useFeedbackStore((s) =>
    s.busyKeys.has("notifications"),
  );

  const activeNoticeText = notificationError || notificationNotice;
  const showNotificationNotice =
    Boolean(activeNoticeText) && dismissedNotice !== activeNoticeText;
  const hasGlobalAlerts = Boolean(
    snapshotError ||
      terminalListError ||
      nativeLanguageError ||
      error ||
      storageError ||
      sleepError ||
      pruneError ||
      showNotificationNotice,
  );

  if (!hasGlobalAlerts) return null;

  return (
    <div className="global-alerts" aria-label={t("系统告警", "System alerts")}>
      {nativeLanguageError && (
        <div className="global-alert warn" role="alert">
          <Icon name="info" className="sm" />
          <span className="global-alert-text">
            {t("原生菜单语言同步失败，桌面菜单可能仍使用旧语言：{error}", "Native menu language sync failed. Desktop menus may still use the previous language: {error}", {
              error: translateBackendText(nativeLanguageError, locale),
            })}
          </span>
          <button type="button" className="btn sm" disabled={nativeLanguageSyncing} onClick={retryNativeLanguageSync}>
            {t("重试语言同步", "Retry language sync")}
          </button>
        </div>
      )}
      {snapshotError && (
        <div className="global-alert error" role="alert">
          <Icon name="info" className="sm" />
          <span className="global-alert-text">
            {t("核心状态同步失败：{error}", "Failed to sync core state: {error}", {
              error: translateBackendText(snapshotError, locale),
            })}
          </span>
          <button
            type="button"
            className="btn sm"
            onClick={() => void refresh()}
          >
            {t("重试", "Retry")}
          </button>
        </div>
      )}
      {terminalListError && (
        <div className="global-alert error" role="alert">
          <Icon name="info" className="sm" />
          <span className="global-alert-text">
            {t(
              "终端权限状态可能已过期：{error}",
              "Terminal access state may be stale: {error}",
              { error: renderMessage(terminalListError, locale) },
            )}
          </span>
          <button
            type="button"
            className="btn sm"
            onClick={() => void refresh()}
          >
            {t("重试", "Retry")}
          </button>
        </div>
      )}
      {error && (
        <div className="global-alert error" role="alert">
          <Icon name="info" className="sm" />
          <span className="global-alert-text">{renderMessage(error, locale)}</span>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("关闭错误提示", "Dismiss error")}
            onClick={() => setError("")}
          >
            <Icon name="close" className="sm" />
          </button>
        </div>
      )}
      {storageError && (
        <div className="global-alert error" role="alert">
          <Icon name="info" className="sm" />
          <span className="global-alert-text">
            {t("存储错误：{error}", "Storage error: {error}", { error: storageError })}
          </span>
        </div>
      )}
      {sleepError && (
        <div className="global-alert warn" role="status">
          <Icon name="info" className="sm" />
          <span className="global-alert-text">
            {t("防休眠受限：{error}", "Sleep prevention limited: {error}", { error: sleepError })}
          </span>
        </div>
      )}
      {pruneError && (
        <div className="global-alert warn" role="status">
          <Icon name="info" className="sm" />
          <span className="global-alert-text">
            {t("历史留存清理失败：{error}", "History retention cleanup failed: {error}", { error: pruneError })}
          </span>
        </div>
      )}
      {showNotificationNotice && (
        <div className="global-alert warn" role="status">
          <Icon name="bell" className="sm" />
          <span className="global-alert-text">{renderMessage(activeNoticeText, locale)}</span>
          <button
            type="button"
            className="btn sm"
            disabled={notificationsBusy}
            onClick={() => void enableNotifications()}
          >
            {t("开启通知", "Enable notifications")}
          </button>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("忽略通知提示", "Dismiss notification notice")}
            onClick={() => dismissNotice(activeNoticeText)}
          >
            <Icon name="close" className="sm" />
          </button>
        </div>
      )}
    </div>
  );
}
