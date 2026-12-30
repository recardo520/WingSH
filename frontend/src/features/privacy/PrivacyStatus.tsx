import * as Popover from "@radix-ui/react-popover";
import { useCoreDataStore } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/tabsStore";
import { useI18n } from "../../shared/i18n";
import { Button, ButtonBase } from "../../shared/ui/Controls";
import { formatCount } from "./privacyLabels";
import { usePrivacyStatus } from "./usePrivacyStatus";

export function PrivacyStatus({ open, onOpenChange, onEscapeKeyDown }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onEscapeKeyDown: (event: KeyboardEvent) => void;
}) {
  const { t } = useI18n();
  const openPrivacy = useNavigationStore((s) => s.openPrivacy);
  const privacySummary = useCoreDataStore((s) => s.snapshot?.privacy);
  const { privacyDash, privacyLoading, privacyErr, loadPrivacyPopover } =
    usePrivacyStatus(open, privacySummary);
  const privacyEnabled = Boolean(privacySummary && privacySummary.mode !== "off");
  const sessionHits = privacySummary?.session_hits ?? 0;
  const modelUnavailable = privacySummary?.mode === "rules+model" &&
    ["error", "not_installed", "unsupported"].includes(privacyDash?.model_state ?? "");
  const privacyLabel = !privacyEnabled
    ? t("隐私：关", "Privacy: Off")
    : sessionHits > 0
      ? t("隐私：已开启 · 已替换 {hits}", "Privacy: On · {hits} masked", {
          hits: formatCount(sessionHits),
        })
      : t("隐私：已开启", "Privacy: On");

  return (
    <Popover.Root
      open={open}
      onOpenChange={onOpenChange}
    >
      <Popover.Trigger asChild>
        <ButtonBase
          className={`sf-btn num ${open ? "active" : ""}`}
          aria-label={`${privacyLabel} · ${t("隐私防护速览", "Privacy overview")}`}
          title={t("查看隐私防护速览或进入防护看板", "View privacy shield summary or open cockpit")}
        >
          {privacyEnabled && (
            <span
              className="pv-dot"
              style={{ background: "var(--live)" }}
              aria-hidden="true"
            />
          )}
          <span>{privacyLabel}</span>
        </ButtonBase>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          side="top"
          align="end"
          sideOffset={6}
          collisionPadding={8}
          className="popover-menu radix-popover-surface"
          style={{
            minWidth: "332px",
            maxWidth: "360px",
            padding: 0,
            maxHeight: "min(520px, calc(100vh - 80px))",
            overflowY: "auto",
          }}
          role="dialog"
          aria-label={t("隐私防护速览", "Privacy overview")}
          onEscapeKeyDown={onEscapeKeyDown}
        >
          <div className="pv-pop-card">
            <div className="pv-pop-head">
              <div>
                <div className="pv-pop-title">
                  <span
                    className="pv-dot"
                    style={{
                      background: modelUnavailable
                        ? "var(--warn)"
                        : privacyEnabled
                        ? "var(--pv-emerald)"
                        : "var(--ink-4)",
                    }}
                  />
                  <span>
                    {modelUnavailable
                      ? t("隐私防护需要处理", "Privacy protection needs attention")
                      : privacyEnabled
                      ? t("隐私防护已开启", "Privacy protection on")
                      : t("隐私脱敏未开启", "Privacy redaction off")}
                  </span>
                </div>
              </div>
              <span className="pv-badge mono">{t("本次会话", "Session")}</span>
            </div>

            {modelUnavailable && (
              <div className="msg-warn" role="alert" style={{ margin: 0 }}>
                {t("本地模型暂不可用，AI 输出读取受阻", "Local model unavailable; AI output reading is blocked")}
              </div>
            )}

            {privacyDash?.health.incomplete && (
              <div className="msg-warn" role="alert" style={{ margin: 0 }}>
                {t("历史统计写入受限：{reason}", "History stats write limited: {reason}", {
                  reason: privacyDash.health.error || t("部分历史计数暂未写入磁盘", "Some historical counts were not persisted to disk"),
                })}
              </div>
            )}

            {privacyErr && (
              <div className="msg-error" role="alert" style={{ margin: 0 }}>
                {privacyErr}
              </div>
            )}

            <div className="pv-pop-metrics">
              <div style={{ display: "flex", alignItems: "baseline", gap: "var(--space-6)" }}>
                <span className="pv-pop-big num">
                  {formatCount(
                    privacyDash?.total_hits ?? privacySummary?.session_hits ?? 0,
                  )}
                </span>
                <span className="footnote">{t("次替换", "redactions")}</span>
              </div>
            </div>

            {privacyLoading && !privacyDash && (
              <p className="footnote" role="status">{t("读取中…", "Loading…")}</p>
            )}

            <div className="pv-pop-actions">
              {(!privacyEnabled || modelUnavailable) && (
                <Button
                  size="sm"
                  onClick={() => {
                    onOpenChange(false);
                    openPrivacy("rules");
                  }}
                >
                  {t("防护设置", "Protection settings")}
                </Button>
              )}
              <Button
                size="sm"
                onClick={() => {
                  onOpenChange(false);
                  openPrivacy("mappings");
                }}
              >
                {t("替换明细", "Mappings")}
              </Button>
              {privacyErr && (
                <Button
                  size="sm"
                  disabled={privacyLoading}
                  onClick={() => void loadPrivacyPopover()}
                >
                  {t("重试", "Retry")}
                </Button>
              )}
            </div>
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
