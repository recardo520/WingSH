import { FormField } from "../../../shared/patterns";
import { Textarea } from "../../../shared/ui/Controls";
import { translateBackendText, useI18n } from "../../../shared/i18n";
import { Icon } from "../../../shared/ui/Icon";

export function PrivacyPreviewCard({
  open,
  onToggle,
  sample,
  onSampleChange,
  preview,
  previewBusy,
  previewError,
}: {
  open: boolean;
  onToggle: (open: boolean) => void;
  sample: string;
  onSampleChange: (val: string) => void;
  preview: string;
  previewBusy: boolean;
  previewError: string;
}) {
  const { t, locale } = useI18n();

  return (
    <details
      className="disclosure"
      style={{ marginBottom: 0 }}
      open={open}
      onToggle={(e) => onToggle(e.currentTarget.open)}
    >
      <summary>
        <span>{t("测试脱敏效果", "Redaction preview")}</span>
        <span className="muted" style={{ marginLeft: "auto", fontSize: "var(--text-small)" }}>
          {t("按当前草稿本地预览", "Local preview using current draft")}
        </span>
        <Icon name="chevron" className="sm" />
      </summary>
      <div className="disclosure-body">
        <div className="privacy-preview-grid">
          <FormField style={{ marginBottom: 0 }}>
            <label>
              {t("测试文本（最多 64 KiB）", "Sample text (max 64 KiB)")}
              <Textarea
                aria-label={t(
                  "测试文本（最多 64 KiB）",
                  "Sample text (max 64 KiB)",
                )}
                rows={4}
                value={sample}
                onChange={(e) => onSampleChange(e.target.value)}
                spellCheck={false}
                autoComplete="off"
                placeholder={t(
                  "粘贴示例日志或配置，实时查看脱敏效果",
                  "Paste sample logs or config to preview redaction in real time",
                )}
                style={{ marginTop: "var(--space-6)" }}
              />
            </label>
          </FormField>
          <FormField style={{ marginBottom: 0 }}>
            <label>
              {t("脱敏结果", "Redacted output")}
              <Textarea
                aria-label={t("脱敏结果", "Redacted output")}
                rows={4}
                value={
                  previewBusy
                    ? t("正在本地检测…", "Scanning locally…")
                    : preview
                }
                readOnly
                aria-busy={previewBusy}
                placeholder={t(
                  "输入测试文本后显示结果",
                  "Enter sample text to see redacted output",
                )}
                style={{ marginTop: "var(--space-6)" }}
              />
            </label>
          </FormField>
        </div>
        {previewError && (
          <p className="msg-error" role="alert">
            {translateBackendText(previewError, locale)}
          </p>
        )}
      </div>
    </details>
  );
}
