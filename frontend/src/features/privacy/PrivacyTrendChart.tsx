import { useState } from "react";
import type { PrivacyTrendPoint, PrivacyWindow } from "../../api";
import { useI18n } from "../../shared/i18n";
import { formatBucketFull, formatBucketLabel, formatCount } from "./privacyLabels";

function buildSmoothPath(pts: { x: number; y: number }[]): string {
  if (pts.length < 2) return "";
  let d = `M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)}`;
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[Math.max(0, i - 1)];
    const p1 = pts[i];
    const p2 = pts[i + 1];
    const p3 = pts[Math.min(pts.length - 1, i + 2)];
    const cp1x = p1.x + (p2.x - p0.x) / 6;
    const cp1y = Math.max(Math.min(p1.y, p2.y), Math.min(Math.max(p1.y, p2.y), p1.y + (p2.y - p0.y) / 6));
    const cp2x = p2.x - (p3.x - p1.x) / 6;
    const cp2y = Math.max(Math.min(p1.y, p2.y), Math.min(Math.max(p1.y, p2.y), p2.y - (p3.y - p1.y) / 6));
    d += ` C ${cp1x.toFixed(1)} ${cp1y.toFixed(1)}, ${cp2x.toFixed(1)} ${cp2y.toFixed(1)}, ${p2.x.toFixed(1)} ${p2.y.toFixed(1)}`;
  }
  return d;
}

export function PrivacyTrendChart({
  series,
  windowKind,
}: {
  series: PrivacyTrendPoint[];
  windowKind: PrivacyWindow;
}) {
  const { t } = useI18n();
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  if (!series.length) {
    return (
      <div className="pv-chart-empty">
        <span>
          {t("当前时间窗暂无趋势采样点", "No trend data in this window")}
        </span>
      </div>
    );
  }

  // Ensure at least 2 points for spline rendering if session has only 1 bucket.
  const points = series.length === 1 ? [series[0], series[0]] : series;
  const W = 520;
  const H = 140;
  const padL = 10;
  const padR = 10;
  const padT = 14;
  const padB = 22;
  const innerW = W - padL - padR;
  const innerH = H - padT - padB;

  const totals = points.map((s) => s.rule_hits + s.model_hits + (s.joint_hits ?? 0) + s.custom_hits);
  const maxVal = Math.max(4, ...totals, ...points.map((s) => s.restored)) * 1.16;

  const totalPts = totals.map((val, i) => ({
    x: padL + (innerW * i) / Math.max(1, points.length - 1),
    y: padT + innerH - (val / maxVal) * innerH,
  }));
  const restorePts = points.map((s, i) => ({
    x: padL + (innerW * i) / Math.max(1, points.length - 1),
    y: padT + innerH - (s.restored / maxVal) * innerH,
  }));

  const lineTotal = buildSmoothPath(totalPts);
  const areaTotal = `${lineTotal} L ${totalPts[totalPts.length - 1].x.toFixed(1)} ${(padT + innerH).toFixed(1)} L ${totalPts[0].x.toFixed(1)} ${(padT + innerH).toFixed(1)} Z`;
  const lineRestore = buildSmoothPath(restorePts);
  const gridYs = [0.33, 0.66, 1].map((r) => (padT + innerH * r).toFixed(1));

  const safeIdx =
    hoverIdx !== null && hoverIdx < series.length ? hoverIdx : series.length - 1;
  const ptIdx = series.length === 1 ? 1 : safeIdx;
  const activeItem = series[safeIdx];
  const activePt = totalPts[ptIdx];
  const activeResPt = restorePts[ptIdx];

  // Thin out X-axis labels cleanly for 30-day series
  const labelStride = series.length > 10 ? Math.ceil(series.length / 7) : 1;

  return (
    <div
      className="pv-chart"
      aria-label={t(
        "脱敏与安全还原趋势图",
        "Redaction and safe restore trend chart",
      )}
    >
      <div className="pv-chart-head">
        <div className="pv-chart-legend">
          <span>
            <i className="pv-swatch" style={{ background: "var(--pv-cyan)" }} />
            {t("拦截总量", "Redacted")}
          </span>
          <span>
            <i className="pv-swatch dashed" style={{ background: "var(--pv-emerald)" }} />
            {t("安全还原", "Safe restores")}
          </span>
        </div>
        <div className="pv-chart-readout mono num">
          <strong>{formatBucketFull(activeItem.bucket_start, windowKind)}</strong>
          <span className="pv-dim">|</span>
          <span>
            {t("规则 {n}", "Rules {n}", { n: formatCount(activeItem.rule_hits) })}
          </span>
          {(activeItem.joint_hits ?? 0) > 0 && (
            <span>
              {t("共同命中 {n}", "Overlap {n}", {
                n: formatCount(activeItem.joint_hits),
              })}
            </span>
          )}
          {activeItem.model_hits > 0 && (
            <>
              <span className="pv-dim">+</span>
              <span style={{ color: "var(--pv-violet)" }}>
                {t("模型 {n}", "Model {n}", {
                  n: formatCount(activeItem.model_hits),
                })}
              </span>
            </>
          )}
          {activeItem.custom_hits > 0 && (
            <>
              <span className="pv-dim">+</span>
              <span style={{ color: "var(--pv-emerald)" }}>
                {t("自定义 {n}", "Custom {n}", {
                  n: formatCount(activeItem.custom_hits),
                })}
              </span>
            </>
          )}
          <span className="pv-dim">·</span>
          <span style={{ color: "var(--pv-emerald)" }}>
            {t("还原 {n}", "Restored {n}", {
              n: formatCount(activeItem.restored),
            })}
          </span>
        </div>
      </div>

      <svg
        viewBox={`0 0 ${W} ${H}`}
        className="pv-spline-svg"
        role="img"
        aria-label={t(
          "拦截与安全还原曲线",
          "Redaction and safe restore chart",
        )}
        onMouseLeave={() => setHoverIdx(null)}
      >
        <defs>
          <linearGradient id="pvAuroraArea" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="var(--pv-cyan)" stopOpacity="0.24" />
            <stop offset="60%" stopColor="var(--pv-indigo)" stopOpacity="0.07" />
            <stop offset="100%" stopColor="var(--pv-indigo)" stopOpacity="0" />
          </linearGradient>
          <linearGradient id="pvAuroraStroke" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0%" stopColor="var(--pv-cyan)" />
            <stop offset="55%" stopColor="var(--pv-indigo)" />
            <stop offset="100%" stopColor="var(--accent)" />
          </linearGradient>
        </defs>

        {gridYs.map((y) => (
          <line
            key={y}
            x1={padL}
            y1={y}
            x2={W - padR}
            y2={y}
            stroke="var(--line)"
            strokeDasharray="2 3"
          />
        ))}

        <path d={areaTotal} fill="url(#pvAuroraArea)" />
        <path
          d={lineTotal}
          fill="none"
          stroke="url(#pvAuroraStroke)"
          strokeWidth="2.1"
          strokeLinecap="round"
        />
        <path
          d={lineRestore}
          fill="none"
          stroke="var(--pv-emerald)"
          strokeWidth="1.5"
          strokeDasharray="4 3"
          strokeLinecap="round"
          opacity="0.9"
        />

        <line
          x1={activePt.x.toFixed(1)}
          y1={padT}
          x2={activePt.x.toFixed(1)}
          y2={padT + innerH}
          stroke="var(--line-strong)"
          strokeWidth="1"
        />
        <circle
          cx={activePt.x.toFixed(1)}
          cy={activePt.y.toFixed(1)}
          r="5.5"
          fill="var(--pv-cyan)"
          opacity="0.22"
        />
        <circle
          cx={activePt.x.toFixed(1)}
          cy={activePt.y.toFixed(1)}
          r="3"
          fill="var(--pv-cyan)"
          stroke="var(--bg-canvas)"
          strokeWidth="1.5"
        />
        <circle
          cx={activeResPt.x.toFixed(1)}
          cy={activeResPt.y.toFixed(1)}
          r="2.6"
          fill="var(--pv-emerald)"
          stroke="var(--bg-canvas)"
          strokeWidth="1.3"
        />

        {series.map((s, i) => {
          const x =
            series.length === 1
              ? padL + innerW / 2
              : padL + (innerW * i) / Math.max(1, series.length - 1);
          const colW = innerW / Math.max(1, series.length - 1);
          const showLabel =
            i === 0 || i === series.length - 1 || i % labelStride === 0;
          return (
            <g key={s.bucket_start}>
              {showLabel && (
                <text
                  x={x.toFixed(1)}
                  y={H - 3}
                  textAnchor="middle"
                  fontSize="10"
                  fill={i === safeIdx ? "var(--ink)" : "var(--ink-3)"}
                  fontFamily="var(--font-mono)"
                >
                  {formatBucketLabel(s.bucket_start, windowKind)}
                </text>
              )}
              <rect
                x={(x - colW / 2).toFixed(1)}
                y={padT}
                width={Math.max(14, colW).toFixed(1)}
                height={innerH + 16}
                fill="transparent"
                style={{ cursor: "crosshair" }}
                onMouseEnter={() => setHoverIdx(i)}
              />
            </g>
          );
        })}
      </svg>
    </div>
  );
}
