import { showUpdate, useUpdateSchedule, useUpdateStore } from "../app/state/stores/updateStore";
import { Icon } from "../shared/ui/Icon";
import appIconUrl from "../shared/assets/wingsh-icon.svg";
import { isMac } from "../api";
import { useI18n } from "../shared/i18n";
import type { SettingsTab } from "../features/settings/SettingsSheet";
import { useCoreDataStore } from "../app/state/coreStore";
import { useNavigationStore, useSessionsStore } from "../app/state/tabsStore";

export interface ActivityRailProps {
  sidebarOpen: boolean;
  onShowSidebar: () => void;
  onOpenSettings: (tab?: SettingsTab) => void;
}

export function ActivityRail({
  sidebarOpen,
  onShowSidebar,
  onOpenSettings,
}: ActivityRailProps) {
  const { t } = useI18n();
  useUpdateSchedule();
  const updateAvailable = useUpdateStore(showUpdate);
  const privacy = useCoreDataStore((s) => s.snapshot?.privacy);
  const mainView = useNavigationStore((s) => s.mainView);
  const openWorkspace = useNavigationStore((s) => s.openWorkspace);
  const openLibrary = useNavigationStore((s) => s.openLibrary);
  const openHistory = useNavigationStore((s) => s.openHistory);
  const openPrivacy = useNavigationStore((s) => s.openPrivacy);
  const openAISetup = useNavigationStore((s) => s.openAISetup);
  const sessions = useSessionsStore((s) => s.sessions);

  const privacyActive = Boolean(privacy && privacy.mode !== "off");
  const sessionHits = privacy?.session_hits ?? 0;
  const privacyTitle = privacyActive
    ? sessionHits > 0
      ? t("隐私防护 · 本次已脱敏 {n} 次", "Privacy shield · {n} redactions this session", { n: sessionHits })
      : t("隐私防护 · 保护运行中", "Privacy shield · Active")
    : t("隐私防护", "Privacy shield");

  return (
    <aside className="activity-rail" aria-label={t("主导航栏", "Primary navigation")}>
      <div className="rail-top">
        <button
          type="button"
          className="rail-mark"
          aria-label={t("WingSH · 连接库", "WingSH · Connection Library")}
          title={t("WingSH · 返回连接库", "WingSH · Go to Connection Library")}
          onClick={openLibrary}
        >
          <img className="rail-mark-icon" src={appIconUrl} width={24} height={24} alt="" aria-hidden="true" />
        </button>
      </div>

      <nav className="rail-nav" aria-label={t("视图切换", "Views")}>
        <button
          type="button"
          className={`rail-btn ${mainView === "session" ? "active" : ""}`}
          aria-label={t("会话", "Sessions")}
          aria-pressed={mainView === "session"}
          title={t("会话", "Sessions")}
          onClick={() => {
            openWorkspace();
            if (sessions.length === 0 && !sidebarOpen) {
              onShowSidebar();
            }
          }}
        >
          <Icon name="terminal" /><span className="rail-label">{t("会话", "Sessions")}</span>
        </button>

        <button
          type="button"
          className={`rail-btn ${mainView === "library" ? "active" : ""}`}
          data-tour="hosts-nav"
          aria-label={t("连接库", "Connections")}
          aria-pressed={mainView === "library"}
          title={t("连接库", "Connections")}
          onClick={openLibrary}
        >
          <Icon name="grid" /><span className="rail-label">{t("连接", "Library")}</span>
        </button>

        <button
          type="button"
          className={`rail-btn ${mainView === "history" ? "active" : ""}`}
          data-tour="history-nav"
          aria-label={t("任务与回放", "Jobs & Replay")}
          aria-pressed={mainView === "history"}
          title={t("任务与回放", "Jobs & Replay")}
          onClick={openHistory}
        >
          <Icon name="clock" /><span className="rail-label">{t("任务", "Jobs")}</span>
        </button>

        <button
          type="button"
          className={`rail-btn ${mainView === "privacy" ? "active" : ""}`}
          data-tour="privacy-nav"
          aria-label={t("隐私防护", "Privacy Shield")}
          aria-pressed={mainView === "privacy"}
          title={privacyTitle}
          onClick={() => openPrivacy("stats")}
        >
          <Icon name="shield" /><span className="rail-label">{t("隐私", "Privacy")}</span>
          {privacyActive && (
            <span className="rail-dot live" aria-hidden="true" />
          )}
        </button>
        <button
          type="button"
          className={`rail-btn ${mainView === "ai-setup" ? "active" : ""}`}
          data-tour="ai-nav"
          aria-label={t("AI 接入", "AI Setup")}
          aria-pressed={mainView === "ai-setup"}
          title={t("AI 接入", "AI Setup")}
          onClick={openAISetup}
        >
          <Icon name="link" /><span className="rail-label">{t("AI 接入", "AI Setup")}</span>
        </button>
      </nav>

      <div className="rail-foot">
        <button
          type="button"
          className="rail-btn"
          aria-label={t("设置", "Settings")}
          title={updateAvailable ? t("有可用更新", "Update available") : t("设置 ({key})", "Settings ({key})", { key: isMac ? "⌘," : "Ctrl+," })}
          onClick={() => onOpenSettings(updateAvailable ? "about" : "general")}
        >
          {updateAvailable && <span className="rail-dot live" aria-hidden="true" />}
          <Icon name="settings" /><span className="rail-label">{t("设置", "Settings")}</span>
        </button>
      </div>
    </aside>
  );
}
