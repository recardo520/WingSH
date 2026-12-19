import { Radio } from "../../shared/ui/Controls";
import { usePreferencesStore } from "../../app/state/stores/preferencesStore";
import { useI18n } from "../../shared/i18n";
import { getTheme, themes } from "../../shared/theme/registry";
import { Icon } from "../../shared/ui/Icon";

export function AppearancePanel() {
  const { t } = useI18n();
  const mode = usePreferencesStore((s) => s.themeMode);
  const resolved = usePreferencesStore((s) => s.resolvedTheme);
  const themeId = usePreferencesStore((s) => s.themeId);
  const setMode = usePreferencesStore((s) => s.setThemeMode);
  const setTheme = usePreferencesStore((s) => s.setThemeId);
  const selected = getTheme(themeId);
  const current = selected[resolved];

  return (
    <div className="appearance-panel">
      <section className="appearance-mode">
        <h4 id="appearance-mode">{t("显示模式", "Display mode")}</h4>
        <div className="appearance-switch" role="radiogroup" aria-labelledby="appearance-mode">
          {([
            ["system", t("跟随系统", "System")],
            ["light", t("浅色", "Light")],
            ["dark", t("深色", "Dark")],
          ] as const).map(([value, label]) => (
            <label key={value}>
              <Radio name="theme" value={value} checked={mode === value} onChange={() => setMode(value)} />
              {label}
            </label>
          ))}
        </div>
      </section>
      <section>
        <div className="appearance-heading">
          <h4 id="appearance-colors">{t("主题配色", "Color theme")}</h4>
          <span aria-live="polite">
            {t(selected.zh, selected.en)} · {t(current.variant.zh, current.variant.en)}
          </span>
        </div>
        <div className="settings-themes" role="radiogroup" aria-labelledby="appearance-colors">
          {themes.map((theme) => {
            const palette = theme[resolved];
            return (
              <label className="settings-option" key={theme.id}>
                <Radio name="themeId" value={theme.id} checked={themeId === theme.id} onChange={() => setTheme(theme.id)} />
                <span className="theme-swatch" aria-hidden="true" style={{ background: palette.canvas }}>
                  <span style={{ background: palette.tabwell }} />
                  <span style={{ background: palette.primary }} />
                  <span style={{ background: palette.highlight }} />
                </span>
                <span>{t(theme.zh, theme.en)}</span>
                <Icon name="check" className="option-check" />
              </label>
            );
          })}
        </div>
      </section>
      <section>
        <h4>{t("效果预览", "Preview")}</h4>
        <div className="theme-preview" role="img" aria-label={t("多主机标签与终端配色预览", "Host tabs and terminal preview")}>
          <div className="preview-tabs">
            <span>{t("连接库", "Connections")}</span>
            <span className="preview-current"><i />web-01 <Icon name="close" className="sm" /></span>
            <span><i />db-02</span>
          </div>
          <div className="preview-tools">
            <strong>{t("终端 1", "Terminal 1")}</strong>
            <span>{t("文件管理", "Files")}</span>
            <span>{t("已连接", "Connected")}</span>
          </div>
          <div className="preview-terminal" style={{ color: current.foreground }}>
            <div><b>dev@web-01</b> <em>~/app</em> $ ls</div>
            <div><em>bin/　 logs/　src/</em>　<mark style={{ background: current.selection, color: current.selectionText }}>config.yml</mark></div>
            <div><b>dev@web-01</b> <em>~/app</em> $ <i style={{ background: current.cursor }} /></div>
          </div>
          <div className="preview-footer"><span>CPU　8%</span><span>{t("内存", "RAM")}　36%</span><span>24 ms</span></div>
        </div>
      </section>
    </div>
  );
}
