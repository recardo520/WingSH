import { useState } from "react";
import type { PrivacyCategoryStat } from "../../api";
import { useI18n } from "../../shared/i18n";
import { PRIVACY_CATEGORIES, formatCount } from "./privacyLabels";

export function PrivacySpectrumBar({
  categories,
  totalHits,
}: {
  categories: PrivacyCategoryStat[];
  totalHits: number;
}) {
  const { t } = useI18n();
  const [hoverCat, setHoverCat] = useState<string | null>(null);

  const byKey = new Map(categories.map((c) => [c.category, c]));
  const rows = PRIVACY_CATEGORIES.map((meta) => {
    const stat = byKey.get(meta.key);
    return {
      ...meta,
      rule_hits: stat?.rule_hits ?? 0,
      model_hits: (stat?.model_hits ?? 0) + (stat?.joint_hits ?? 0),
      custom_hits: stat?.custom_hits ?? 0,
      total_hits: stat?.total_hits ?? 0,
    };
  });

  const nonZero = rows.filter((r) => r.total_hits > 0);

  return (
    <section
      className="pv-surface pv-spectrum"
      aria-label={t("敏感类别光谱分布", "Sensitive category distribution")}
    >
      <div className="pv-section-head">
        <span className="pv-section-title">
          {t("敏感类别分布", "Category distribution")}
        </span>
      </div>

      <div className="pv-ribbon" role="presentation">
        {nonZero.length === 0 ? (
          <div className="pv-ribbon-empty" />
        ) : (
          nonZero.map((r) => {
            const pct = Math.max(3, (r.total_hits / Math.max(1, totalHits)) * 100);
            const dimmed = hoverCat !== null && hoverCat !== r.key;
            return (
              <div
                key={r.key}
                className={`pv-ribbon-seg ${dimmed ? "dimmed" : ""}`}
                style={{ width: `${pct.toFixed(1)}%`, background: r.color }}
                title={t("{label}：{count} 次", "{label}: {count}", {
                  label: r.label,
                  count: formatCount(r.total_hits),
                })}
                onMouseEnter={() => setHoverCat(r.key)}
                onMouseLeave={() => setHoverCat(null)}
              />
            );
          })
        )}
      </div>

      <div className="pv-cat-grid">
        {rows.map((r) => {
          const pct =
            totalHits > 0 ? Math.round((r.total_hits / totalHits) * 100) : 0;
          const active = hoverCat === r.key;
          return (
            <div
              key={r.key}
              className={`pv-cat-item ${active ? "active" : ""}`}
              onMouseEnter={() => setHoverCat(r.key)}
              onMouseLeave={() => setHoverCat(null)}
            >
              <div className="pv-cat-top">
                <span className="pv-dot" style={{ background: r.color }} />
                <span className="pv-cat-name">{r.label}</span>
                <span className="mono pv-cat-pct">{pct}%</span>
              </div>
              <div className="pv-cat-val">
                <strong className="num">{formatCount(r.total_hits)}</strong>
                {r.model_hits > 0 ? (
                  <span style={{ color: "var(--pv-violet)" }}>
                    {t("含模型 {n}", "Model {n}", {
                      n: formatCount(r.model_hits),
                    })}
                  </span>
                ) : r.custom_hits > 0 ? (
                  <span style={{ color: "var(--pv-emerald)" }}>
                    {t("自定义 {n}", "Custom {n}", {
                      n: formatCount(r.custom_hits),
                    })}
                  </span>
                ) : (
                  <span className="footnote">
                    {r.total_hits > 0
                      ? t("规则检出", "Built-in rules")
                      : t("暂无命中", "No hits")}
                  </span>
                )}
              </div>
              <div className="pv-cat-desc">{r.desc}</div>
            </div>
          );
        })}
      </div>
    </section>
  );
}
