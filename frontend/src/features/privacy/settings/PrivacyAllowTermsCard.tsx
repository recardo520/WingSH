import type { Host } from "../../../api";
import { useI18n } from "../../../shared/i18n";
import type { PrivacyAllowTerm } from "./types";

export function PrivacyAllowTermsCard({
  terms,
  hosts,
  onChange,
}: {
  terms: PrivacyAllowTerm[];
  hosts: Host[];
  onChange: (next: PrivacyAllowTerm[]) => void;
}) {
  const { t } = useI18n();

  return (
    <div className="inset-group">
      <div className="inset-block">
        <span className="insp-label">
          {t("误判例外（精确匹配）", "Allowlist terms (exact match)")}
        </span>
        <p className="footnote">
          {t(
            "仅对所选 PII / 网络类别的精确值生效，可限定单台主机；加密保存在本机，最多 500 条。",
            "Applies only to exact matches in the selected PII or Network category, optionally scoped to one host. Stored encrypted locally (up to 500 entries).",
          )}
        </p>
        {terms.map((term, index) => (
          <div className="privacy-exception-row" key={index}>
            <input
              className="native-input"
              aria-label={t("例外值 {n}", "Allowlist value {n}", {
                n: index + 1,
              })}
              value={term.value}
              maxLength={256}
              onChange={(e) =>
                onChange(
                  terms.map((v, i) =>
                    i === index ? { ...v, value: e.target.value } : v,
                  ),
                )
              }
            />
            <select
              className="native-input"
              aria-label={t("例外类别 {n}", "Allowlist category {n}", {
                n: index + 1,
              })}
              value={term.category}
              onChange={(e) =>
                onChange(
                  terms.map((v, i) =>
                    i === index
                      ? { ...v, category: e.target.value as "pii" | "network" }
                      : v,
                  ),
                )
              }
            >
              <option value="network">{t("网络地址", "Network")}</option>
              <option value="pii">{t("个人隐私", "Personal PII")}</option>
            </select>
            <select
              className="native-input"
              aria-label={t("例外主机 {n}", "Allowlist host {n}", {
                n: index + 1,
              })}
              value={term.host_id || ""}
              onChange={(e) =>
                onChange(
                  terms.map((v, i) =>
                    i === index ? { ...v, host_id: e.target.value } : v,
                  ),
                )
              }
            >
              <option value="">{t("全部主机", "All hosts")}</option>
              {hosts.map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name}
                </option>
              ))}
            </select>
            <button
              type="button"
              className="btn sm"
              aria-label={t("删除例外 {n}", "Remove allowlist term {n}", {
                n: index + 1,
              })}
              onClick={() => onChange(terms.filter((_, i) => i !== index))}
            >
              {t("删除", "Remove")}
            </button>
          </div>
        ))}
        <button
          type="button"
          className="btn sm"
          disabled={terms.length >= 500}
          onClick={() =>
            onChange([...terms, { value: "", category: "network", host_id: "" }])
          }
        >
          {t("添加误判例外", "Add allowlist term")}
        </button>
      </div>
    </div>
  );
}
