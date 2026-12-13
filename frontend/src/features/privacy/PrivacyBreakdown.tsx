import { useState } from "react";
import { Icon } from "../../shared/ui/Icon";
import type { PrivacyDashboard } from "../../api";
import { translateBackendText, useI18n } from "../../shared/i18n";
import {
  channelLabel,
  denyReasonLabel,
  formatBytes,
  formatCount,
  formatShortTime,
} from "./privacyLabels";
import { modelStateLabel } from "./settings/types";

function formatShare(hits: number, total: number) {
  if (!total) return "—";
  const pct = Math.round((hits / total) * 1000) / 10;
  if (hits > 0 && pct === 0) return "<0.1%";
  if (hits < total && pct === 100) return ">99.9%";
  return `${pct}%`;
}

export function PrivacyBreakdown({
  dashboard,
  mode,
  clearing,
  clearError,
  onClearStats,
}: {
  dashboard: PrivacyDashboard;
  mode: string | undefined;
  clearing: boolean;
  clearError: string;
  onClearStats: () => Promise<void>;
}) {
  const { t, locale } = useI18n();
  const [tab, setTab] = useState<"hosts" | "channels" | "events">("hosts");
  const [confirmClear, setConfirmClear] = useState(false);

  const modelState = mode === "rules+model" ? dashboard.model_state : undefined;
  const modelStatus = mode === "rules"
    ? t("仅使用规则，模型未启用", "Rules only · Model disabled")
    : mode === "off"
      ? t("隐私防护已关闭", "Privacy protection off")
      : modelStateLabel(modelState);

  const totalHits = Math.max(0, dashboard.total_hits);
  const {
    rule_hits: rules,
    joint_hits: joint,
    model_only_hits: model,
    custom_hits: custom,
  } = dashboard;
  const automatic = rules + joint + model;
  const segments = [
    { label: t("仅规则", "Rules only"), hits: rules, color: "var(--pv-cyan)" },
    { label: t("规则与模型共同命中", "Rules + model"), hits: joint, color: "var(--pv-emerald)" },
    { label: t("仅模型", "Model only"), hits: model, color: "var(--pv-violet)" },
  ];

  const maxHostHits = Math.max(1, ...dashboard.hosts.map((h) => h.hits));
  const mapperLimit = Math.max(1, dashboard.mapper.limit || 10000);
  const mapperMaxBytes = Math.max(1, dashboard.mapper.max_bytes || 4 * 1024 * 1024);
  const mapperRatio = Math.max(
    dashboard.mapper.entries / mapperLimit,
    dashboard.mapper.bytes / mapperMaxBytes,
  );
  const filledTicks =
    dashboard.mapper.entries === 0
      ? 0
      : Math.max(1, Math.min(24, Math.round(mapperRatio * 24)));
  const tickColor =
    mapperRatio > 0.85
      ? "var(--danger)"
      : mapperRatio > 0.6
        ? "var(--warn)"
        : "var(--pv-emerald)";

  return (
    <div className="pv-lower-grid">
      <section
        className="pv-surface pv-lower-left"
        aria-label={t("维度拆解与边界拦截", "Breakdown and guard events")}
      >
        <div className="pv-lower-head">
          <div className="pv-seg" role="tablist" aria-label={t("拆解维度", "Breakdown tabs")}>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "hosts"}
              className={tab === "hosts" ? "active" : ""}
              onClick={() => setTab("hosts")}
            >
              {t("按主机", "By host")}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "channels"}
              className={tab === "channels" ? "active" : ""}
              onClick={() => setTab("channels")}
            >
              {t("按通道", "By channel")}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "events"}
              className={tab === "events" ? "active" : ""}
              onClick={() => setTab("events")}
            >
              {t("边界拦截（{n}）", "Guard events ({n})", {
                n: formatCount(dashboard.total_blocked),
              })}
            </button>
          </div>
          <span className="footnote">
            {tab === "hosts"
              ? t("拦截数 · ↳ 安全还原", "Redacted · ↳ Restored")
              : tab === "channels"
                ? t("交互终端按屏幕更新计次", "Terminal counts per screen update")
                : t("仅记录脱敏拦截原因分类", "Logs guard block reasons only")}
          </span>
        </div>

        <div className="pv-list-body">
          {tab === "hosts" &&
            (dashboard.hosts.length === 0 ? (
              <div className="pv-empty-inline">
                {t(
                  "当前时间窗暂无主机脱敏记录",
                  "No host redactions in this window",
                )}
              </div>
            ) : (
              dashboard.hosts.map((h) => {
                const pct = Math.max(4, Math.round((h.hits / maxHostHits) * 100));
                return (
                  <div className="pv-list-row" key={h.host_id || h.host_name}>
                    <span
                      className="pv-dot"
                      style={{
                        background: h.deleted ? "var(--ink-4)" : "var(--pv-emerald)",
                      }}
                    />
                    <span className="pv-row-name" title={h.host_name || h.host_id}>
                      {h.host_name || h.host_id}
                      {h.deleted && (
                        <em className="pv-del-tag">{t("已删除", "Deleted")}</em>
                      )}
                    </span>
                    <div className="pv-row-bar">
                      <div className="pv-row-bar-fill" style={{ width: `${pct}%` }} />
                    </div>
                    <span className="pv-row-metrics mono num">
                      <span>{formatCount(h.hits)}</span>
                      <span className="pv-restore-inline">
                        ↳ {formatCount(h.restored)}
                      </span>
                    </span>
                  </div>
                );
              })
            ))}

          {tab === "channels" &&
            (dashboard.channels.length === 0 ? (
              <div className="pv-empty-inline">
                {t("当前时间窗暂无通道统计", "No channel activity in this window")}
              </div>
            ) : (
              dashboard.channels.map((ch) => {
                const pct =
                  totalHits > 0 ? Math.round((ch.hits / totalHits) * 100) : 0;
                return (
                  <div className="pv-list-row" key={ch.channel}>
                    <span className="pv-row-name">
                      {channelLabel(ch.channel)}
                      {ch.channel === "terminal" && (
                        <em className="pv-del-tag">
                          {t("按屏幕更新", "Per screen update")}
                        </em>
                      )}
                    </span>
                    <div className="pv-row-bar">
                      <div
                        className="pv-row-bar-fill cyan"
                        style={{ width: `${Math.max(ch.hits > 0 ? 4 : 0, pct)}%` }}
                      />
                    </div>
                    <span className="pv-row-metrics mono num">
                      <span>{formatCount(ch.hits)}</span>
                      <span className="footnote">{pct}%</span>
                    </span>
                  </div>
                );
              })
            ))}

          {tab === "events" &&
            (dashboard.guard_events.length === 0 ? (
              <div className="pv-empty-inline">
                {t("当前时间窗暂无边界拒还记录", "No guard events in this window")}
              </div>
            ) : (
              dashboard.guard_events.map((ev) => {
                const info = denyReasonLabel(ev.reason);
                return (
                  <div className="pv-guard-row" key={ev.id}>
                    <span className="pv-reason-tag mono">{info.tag}</span>
                    <div className="pv-guard-body">
                      <div>{info.desc}</div>
                      <div className="footnote">
                        {ev.host_name || ev.host_id} · {channelLabel(ev.channel)} ·{" "}
                        {formatShortTime(ev.created_at)}
                      </div>
                    </div>
                  </div>
                );
              })
            ))}
        </div>
      </section>

      <section
        className="pv-surface pv-lower-right"
        aria-label={t("统计详情", "Statistics details")}
      >
        <details className="disclosure" style={{ margin: 0 }}>
          <summary>
            <span>{t("识别与内存详情", "Detection & memory details")}</span>
            <span className="pv-model-status" data-state={modelState}>
              <i className="pv-dot" />
              {modelStatus}
            </span>
            <Icon name="chevron" className="sm" />
          </summary>
          <div className="disclosure-body pv-health-stack">
            <div className="pv-engine-split">
              <div className="pv-detail-row">
                <span className="pv-section-title">
                  {t("自动识别", "Automatic detection")}
                </span>
                {automatic > 0 && (
                  <strong className="pv-model-extra num">
                    {t(
                      "模型参与 {total} 次，其中额外检出 {extra} 次",
                      "Model matches: {total} · Additional detections: {extra}",
                      { total: formatCount(joint + model), extra: formatCount(model) },
                    )}
                  </strong>
                )}
              </div>
              {automatic > 0 ? (
                <>
                  <div className="pv-engine-bar" aria-hidden="true">
                    {segments.map(({ label, hits, color }) => hits > 0 && (
                      <div key={label} style={{ flex: hits, background: color }} />
                    ))}
                  </div>
                  <div className="pv-detail-row">
                    {segments.map(({ label, hits, color }) => (
                      <span className="pv-engine-label" key={label}>
                        <i className="pv-dot" style={{ background: color }} />
                        {label}
                        <strong className="num">
                          {t("{n} 次", "{n}", { n: formatCount(hits) })}
                        </strong>
                        <span className="num">{formatShare(hits, automatic)}</span>
                      </span>
                    ))}
                  </div>
                </>
              ) : (
                <span className="footnote">
                  {t("所选时段暂无自动识别命中", "No automatic detections in this period")}
                </span>
              )}
            </div>
            <div className="pv-detail-section">
              <div className="pv-detail-row">
                <span className="pv-section-title">{t("自定义敏感词", "Custom terms")}</span>
                <span className="num">
                  {t("命中 {n} 次", "Matches: {n}", { n: formatCount(custom) })}
                  {totalHits > 0 && t(" · 占全部脱敏的 {pct}", " · {pct} of all redactions", {
                    pct: formatShare(custom, totalHits),
                  })}
                </span>
              </div>
              <p className="footnote">
                {t(
                  "自定义敏感词不计入自动识别占比。同一内容多次命中可能重复计数。",
                  "Automatic detection shares exclude custom terms. The same content may be counted more than once.",
                )}
              </p>
            </div>
            <div className="pv-detail-section">
              <div className="pv-detail-row">
                <span className="pv-section-title">{t("内存映射表", "In-memory alias table")}</span>
                <span className="mono num">
                  {formatCount(dashboard.mapper.entries)} / {formatCount(mapperLimit)} ·{" "}
                  {formatBytes(dashboard.mapper.bytes)} / {formatBytes(mapperMaxBytes)}
                </span>
              </div>
              <div
                className="pv-ticks"
                role="meter"
                aria-label={t("内存映射表水位", "Alias memory usage meter")}
                aria-valuemin={0}
                aria-valuemax={mapperLimit}
                aria-valuenow={dashboard.mapper.entries}
              >
                {Array.from({ length: 24 }, (_, idx) => (
                  <span
                    key={idx}
                    className="pv-tick"
                    style={{
                      background: idx < filledTicks ? tickColor : "var(--bg-seg)",
                    }}
                  />
                ))}
              </div>
            </div>
          </div>
        </details>

        <div className="pv-health-foot">
          <span className="footnote">
            {dashboard.health.last_flush_at
              ? t("统计已同步 {time}", "Stats synced {time}", {
                  time: formatShortTime(dashboard.health.last_flush_at),
                })
              : t("暂无同步记录", "Not synced yet")}
          </span>
          {confirmClear ? (
            <div className="inline-actions">
              <button
                type="button"
                className="btn sm danger"
                disabled={clearing}
                onClick={() => {
                  void onClearStats().then(() => setConfirmClear(false));
                }}
              >
                {clearing
                  ? t("清空中…", "Clearing…")
                  : t("确认清空历史统计", "Confirm clear stats")}
              </button>
              <button
                type="button"
                className="btn sm"
                disabled={clearing}
                onClick={() => setConfirmClear(false)}
              >
                {t("取消", "Cancel")}
              </button>
            </div>
          ) : (
            <button
              type="button"
              className="link-btn subtle"
              disabled={clearing}
              onClick={() => setConfirmClear(true)}
            >
              {t("清空历史统计", "Clear stats history")}
            </button>
          )}
        </div>
        {clearError && (
          <p className="msg-error" role="alert" style={{ margin: "6px 0 0" }}>
            {translateBackendText(clearError, locale)}
          </p>
        )}
      </section>
    </div>
  );
}
