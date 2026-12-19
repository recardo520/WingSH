import { Button, LinkButton } from "../../shared/ui/Controls";
import { privacyModeLabel } from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { useI18n, message } from "../../shared/i18n";

import type { SessionInspectorModel } from "./useSessionInspector";

export function InspectorPrivacy({ model }: {
  model: Pick<SessionInspectorModel,
    "copyText"
    | "activeHost"
    | "openPrivacy"
  >;
}) {
  const { t } = useI18n();
  const {
    copyText,
    activeHost,
    openPrivacy,
  } = model;
  return (
    <>
      {/* Section 4: Privacy & New CLI Snippet */}
      <div className="insp-sec">
        <div className="insp-label">
          <span>{t("隐私脱敏与 AI CLI", "Privacy & AI CLI")}</span>
          <LinkButton
            onClick={() => openPrivacy("rules")}
          >
            {t("管理隐私", "Manage privacy")}
          </LinkButton>
        </div>
        <div className="insp-row">
          <span>{t("脱敏保护", "Redaction")}</span>
          <strong
            style={{
              color: activeHost.privacy_enabled
                ? "var(--live)"
                : "var(--ink-3)",
            }}
          >
            {activeHost.privacy_enabled
              ? privacyModeLabel(activeHost.privacy_mode)
              : t("未开启", "Off")}
          </strong>
        </div>
        <div
          style={{
            display: "flex",
            gap: "var(--space-8)",
            flexWrap: "wrap",
            marginTop: "var(--space-2)",
          }}
        >
          <Button
            size="sm"
            onClick={() =>
              void copyText(
                `wingsh run ${JSON.stringify(activeHost.name)} -- 'uname -a'`,
                message("已复制 CLI 命令", "Copied CLI command"),
              )
            }
          >
            <Icon name="copy" className="sm" />
            <span>{t("复制 CLI 命令", "Copy CLI command")}</span>
          </Button>
        </div>
      </div>

    </>
  );
}
