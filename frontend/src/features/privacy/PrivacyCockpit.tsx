import { adaptPrivacyDashboard } from "../../api/adapters";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  desktopCall,
  errorText,
  privacyModeLabel,
  type PrivacyDashboard,
  type PrivacyWindow,
} from "../../api";
import { ProjectSecrets } from "./ProjectSecrets";
import { PrivacyPanel } from "./PrivacyPanel";
import {
  clearScopeGuards,
  getScopeGuardStatus,
} from "../../app/state/stores/dirtyGuardStore";
import {
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
} from "../../app/state/coreStore";
import {
  registerPrivacyNavigator,
  useNavigationStore,
  useSessionsStore,
  type PrivacySubtab,
} from "../../app/state/tabsStore";
import { translateBackendText, tr, useI18n, message } from "../../shared/i18n";
import { PrivacyAirlock } from "./PrivacyAirlock";
import { PrivacyBreakdown } from "./PrivacyBreakdown";
import { formatCount } from "./privacyLabels";
import { PrivacyMappingsTab } from "./PrivacyMappingsTab";
import { PrivacySpectrumBar } from "./PrivacySpectrumBar";
import { PrivacyTrendChart } from "./PrivacyTrendChart";

function formatWindowIncludes(
  raw: string | undefined,
  win: string,
  isEn: boolean,
): string {
  if (!isEn) return raw || win;
  if (
    raw === "本次启动以来" ||
    raw === "本次运行" ||
    raw === "本次进程，自上次清空起" ||
    win === "session"
  ) {
    return "Since app launch";
  }
  const dayMatch = raw?.match(/(\d+)\s*个本地自然日/);
  if (dayMatch) {
    return `Last ${dayMatch[1]} local days (incl. today)`;
  }
  if (win === "7d") return "Last 7 local days (incl. today)";
  if (win === "30d") return "Last 30 local days (incl. today)";
  return raw || win;
}

function formatDeltaBadge(dashboard: PrivacyDashboard): {
  text: string;
  tone: "neutral" | "accent";
} | null {
  if (dashboard.previous_status === "not_applicable") {
    return {
      text: tr("本次运行实时统计", "Live stats for this session"),
      tone: "accent",
    };
  }
  if (dashboard.previous_status === "no_data") {
    return { text: tr("暂无上期基线", "No prior baseline"), tone: "neutral" };
  }
  if (dashboard.previous_status === "available") {
    const prev = dashboard.previous_hits;
    const cur = dashboard.total_hits;
    if (prev === 0) {
      return cur === 0
        ? { text: tr("较上期持平", "No change vs. prior"), tone: "neutral" }
        : {
            text: tr("较上期 +{n}", "+{n} vs. prior", {
              n: formatCount(cur),
            }),
            tone: "accent",
          };
    }
    const pct = Math.round(((cur - prev) / prev) * 100);
    const sign = pct > 0 ? "+" : "";
    return {
      text: tr("{sign}{pct}% 较上期", "{sign}{pct}% vs. prior", {
        sign,
        pct,
      }),
      tone: "accent",
    };
  }
  return null;
}

export function PrivacyCockpit({ visible }: { visible: boolean }) {
  const { t, locale, isEn } = useI18n();
  const privacy = useCoreDataStore((s) => s.snapshot?.privacy);
  const hosts = useCoreDataStore((s) => s.snapshot?.hosts);
  const { refresh } = useCoreActions();
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const returnSource = useNavigationStore((s) => s.privacyReturnSource);
  const privacySubtab = useNavigationStore((s) => s.privacySubtab);
  const setPrivacySubtab = useNavigationStore((s) => s.setPrivacySubtab);

  const [windowKind, setWindowKind] = useState<PrivacyWindow>("7d");
  const [dashboard, setDashboard] = useState<PrivacyDashboard | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [clearing, setClearing] = useState(false);
  const [clearError, setClearError] = useState("");

  // Unsaved-draft guard when embedded PrivacyPanel ("规则与模型") has unsaved edits.
  const [pendingSubtab, setPendingSubtab] = useState<PrivacySubtab | null>(null);

  // Stale-response isolation using (requestSeq, process_id, stats_generation).
  const reqSeqRef = useRef(0);
  const acceptedRef = useRef<{ processId: string; generation: number }>({
    processId: "",
    generation: 0,
  });

  const enabled = Boolean(privacy && privacy.mode !== "off");
  const modelUnavailable = privacy?.mode === "rules+model" &&
    ["error", "not_installed", "unsupported"].includes(dashboard?.model_state ?? "");

  const fetchStats = useCallback(
    async (win: PrivacyWindow) => {
      const seq = ++reqSeqRef.current;
      setLoading(true);
      setError("");
      try {
        const res = adaptPrivacyDashboard(await desktopCall("PrivacyStats", win));
        if (seq !== reqSeqRef.current) return;
        const cur = acceptedRef.current;
        if (
          cur.processId === res.process_id &&
          res.stats_generation < cur.generation
        ) {
          return;
        }
        acceptedRef.current = {
          processId: res.process_id,
          generation: res.stats_generation,
        };
        setDashboard(res);
      } catch (e) {
        if (seq === reqSeqRef.current) setError(errorText(e));
      } finally {
        if (seq === reqSeqRef.current) setLoading(false);
      }
    },
    [],
  );

  // Refresh on visibility, window change, event_seq / stats_generation / process_id / revision change.
  useEffect(() => {
    if (!visible) return;
    void fetchStats(windowKind);
  }, [
    visible,
    windowKind,
    privacy?.event_seq,
    privacy?.stats_generation,
    privacy?.process_id,
    privacy?.revision,
    privacy?.mode,
    fetchStats,
  ]);

  // Schedule local midnight rollover refresh when visible on 7d/30d.
  useEffect(() => {
    if (!visible || windowKind === "session") return;
    const now = new Date();
    const nextMidnight = new Date(
      now.getFullYear(),
      now.getMonth(),
      now.getDate() + 1,
      0,
      0,
      2,
    );
    const delay = Math.max(1000, nextMidnight.getTime() - now.getTime());
    const timer = setTimeout(() => void fetchStats(windowKind), delay);
    return () => clearTimeout(timer);
  }, [visible, windowKind, fetchStats]);

  const requestSubtab = (next: PrivacySubtab) => {
    if (next === privacySubtab) return;
    if (privacySubtab === "rules") {
      const guard = getScopeGuardStatus("privacy");
      if (guard.busy) return;
      if (guard.dirty) {
        setPendingSubtab(next);
        return;
      }
    }
    setPendingSubtab(null);
    setPrivacySubtab(next);
  };

  useEffect(() => {
    registerPrivacyNavigator(requestSubtab);
    return () => {
      registerPrivacyNavigator(null);
    };
  });

  const confirmSwitchSubtab = () => {
    const next = pendingSubtab;
    setPendingSubtab(null);
    clearScopeGuards("privacy");
    if (next) setPrivacySubtab(next);
  };

  const handleClearStats = async () => {
    if (clearing) return;
    setClearing(true);
    setClearError("");
    try {
      await desktopCall("ClearPrivacyStats");
      await refresh();
      await fetchStats(windowKind);
      pushToast(
        message(
          "已清空历史脱敏统计（内存代号保持有效）",
          "Cleared redaction stats history (in-memory aliases remain active)",
        ),
      );
    } catch (e) {
      setClearError(errorText(e));
    } finally {
      setClearing(false);
    }
  };

  const deltaBadge = useMemo(
    () => (dashboard ? formatDeltaBadge(dashboard) : null),
    [dashboard, locale],
  );

  const modeStatusText = !enabled
    ? t("未开启", "Off")
    : privacyModeLabel(privacy?.mode ?? "rules");

  const protectedCount =
    dashboard?.protected_hosts ??
    (hosts?.filter((h) => h.privacy_enabled).length ?? 0);

  return (
    <div
      className="pv-cockpit"
      hidden={!visible}
      aria-label={t("隐私防护驾驶舱", "Privacy shield cockpit")}
    >
      <header className="pv-header">
        <div className="pv-header-left">
          <h1 className="pv-title">{t("隐私防护", "Privacy Shield")}</h1>
          <span
            className={`pv-status-pill ${modelUnavailable ? "warn" : enabled ? "on" : "off"}`}
            role="status"
          >
            <i
              className="pv-dot"
              style={{ background: modelUnavailable ? "var(--warn)" : enabled ? "var(--pv-emerald)" : "var(--ink-4)" }}
            />
            <span>
              {modeStatusText}
              {modelUnavailable ? t(" · 模型暂不可用", " · Model unavailable") : ""}
              {enabled
                ? t(" · 全局 {n} 台受保护", " · {n} protected globally", {
                    n: protectedCount,
                  })
                : ""}
            </span>
          </span>
        </div>

        <div className="pv-header-right">
          {returnSource && <button type="button" className="btn sm" onClick={() => {
            const nav = useNavigationStore.getState();
            if (returnSource.jobId) {
              if (nav.selectedTaskJobId === returnSource.jobId) nav.openHistory();
              else nav.openHostTasks(returnSource.hostId, returnSource.jobId);
            } else if (returnSource.terminalId) useSessionsStore.getState().focusTerminal(returnSource.terminalId);
          }}>{returnSource.jobId ? t("返回任务", "Back to job") : t("返回终端", "Back to terminal")}</button>}

          <div
            className="pv-seg"
            role="tablist"
            aria-label={t("隐私防护视图", "Privacy views")}
          >
            <button
              type="button"
              role="tab"
              aria-selected={privacySubtab === "stats"}
              className={privacySubtab === "stats" ? "active" : ""}
              onClick={() => requestSubtab("stats")}
            >
              {t("防护总览", "Overview")}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={privacySubtab === "mappings"}
              className={privacySubtab === "mappings" ? "active" : ""}
              onClick={() => requestSubtab("mappings")}
            >
              {t("替换明细", "Alias mappings")}
              {(privacy?.active_entities ?? dashboard?.mapper.entries ?? 0) > 0 && (
                <span className="pv-tab-count num">
                  {privacy?.active_entities ?? dashboard?.mapper.entries}
                </span>
              )}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={privacySubtab === "rules"}
              className={privacySubtab === "rules" ? "active" : ""}
              onClick={() => requestSubtab("rules")}
            >
              {t("规则与模型", "Rules & model")}
            </button>
            <button type="button" role="tab"
              aria-selected={privacySubtab === "secrets"}
              className={privacySubtab === "secrets" ? "active" : ""}
              onClick={() => requestSubtab("secrets")}>
              {t("项目机密", "Project secrets")}
            </button>
          </div>
        </div>
      </header>

      <div className="pv-body">
        {visible && privacySubtab === "secrets" && <ProjectSecrets />}
        {privacySubtab === "stats" && (
          <div className="pv-stats-stack">
            {dashboard &&
              (dashboard.health.incomplete ||
                dashboard.health.status === "degraded") && (
                <div className="msg-warn" role="alert">
                  <strong>
                    {t(
                      "历史统计写入受限（部分统计可能不完整）",
                      "Stats storage degraded (history may be incomplete)",
                    )}
                  </strong>
                  {dashboard.health.error
                    ? t("：{err}", ": {err}", {
                        err: translateBackendText(
                          dashboard.health.error,
                          locale,
                        ),
                      })
                    : ""}
                  {dashboard.health.pending_rows > 0
                    ? t(
                        " · 待写入 {n} 条",
                        " · {n} pending writes",
                        { n: dashboard.health.pending_rows },
                      )
                    : ""}
                </div>
              )}

            {error && (
              <div className="msg-error" role="alert">
                <span>
                  {t(
                    "读取脱敏统计失败：{err}",
                    "Failed to load redaction stats: {err}",
                    { err: translateBackendText(error, locale) },
                  )}
                </span>
                <button
                  type="button"
                  className="btn sm"
                  style={{ marginLeft: "10px" }}
                  onClick={() => void fetchStats(windowKind)}
                >
                  {t("重试", "Retry")}
                </button>
              </div>
            )}

            <PrivacyAirlock
              visible={visible && privacySubtab === "stats"}
              enabled={enabled}
              processId={dashboard?.process_id ?? privacy?.process_id ?? ""}
              generation={
                dashboard?.stats_generation ?? privacy?.stats_generation ?? 0
              }
              liveEvents={dashboard?.live_events ?? []}
              liveOldestSeq={dashboard?.live_oldest_seq ?? 0}
              liveLatestSeq={dashboard?.live_latest_seq ?? 0}
              modelBackend={dashboard?.model_backend}
              protectedHosts={protectedCount}
            />

            {!dashboard && loading ? (
              <div className="pv-surface pv-loading-box" role="status">
                {t("正在读取隐私防护统计…", "Loading privacy stats…")}
              </div>
            ) : dashboard ? (
              <>
                <div className="pv-hero-bar">
                  <span className="pv-section-title">
                    {t("脱敏统计与趋势", "Redaction stats & trend")}
                  </span>
                  <div
                    className="pv-seg"
                    role="group"
                    aria-label={t("统计时间范围", "Stats time window")}
                  >
                    {(
                      [
                        ["session", t("本次运行", "Session")],
                        ["7d", t("7 天", "7 days")],
                        ["30d", t("30 天", "30 days")],
                      ] as const
                    ).map(([key, label]) => (
                      <button
                        key={key}
                        type="button"
                        aria-pressed={windowKind === key}
                        className={windowKind === key ? "active" : ""}
                        onClick={() => setWindowKind(key)}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                </div>
                {/* Editorial Hero Metrics + Smooth Bezier Trend Chart */}
                <section
                  className="pv-hero-grid"
                  aria-label={t(
                    "核心防护指标与趋势",
                    "Key protection metrics and trend",
                  )}
                >
                  <div className="pv-hero-left">
                    <div className="pv-hero-kicker">
                      <span>{t("已拦截敏感项", "Sensitive items redacted")}</span>
                      <span>·</span>
                      <span>
                        {formatWindowIncludes(
                          dashboard.window_includes,
                          dashboard.window,
                          isEn,
                        )}
                      </span>
                    </div>
                    <div className="pv-hero-figure-row">
                      <span className="pv-hero-num num">
                        {formatCount(dashboard.total_hits)}
                      </span>
                      {deltaBadge && (
                        <span className={`pv-delta-pill ${deltaBadge.tone}`}>
                          {deltaBadge.text}
                        </span>
                      )}
                    </div>

                    <div className="pv-hero-submetrics">
                      <div>
                        <span className="footnote">
                          {t("安全还原执行", "Safe restores")}
                        </span>
                        <strong
                          className="num"
                          style={{ color: "var(--pv-emerald)" }}
                        >
                          {formatCount(dashboard.total_restored)}
                        </strong>
                      </div>
                      <span className="pv-vsep" />
                      <div>
                        <span className="footnote">
                          {t("有效代号", "Active aliases")}
                        </span>
                        <strong className="num">
                          {formatCount(dashboard.mapper.entries)}
                        </strong>
                      </div>
                      <span className="pv-vsep" />
                      <div>
                        <span className="footnote">
                          {t("越界引用拦截", "Guard events")}
                        </span>
                        <strong
                          className="num"
                          style={{ color: "var(--pv-amber)" }}
                        >
                          {formatCount(dashboard.total_blocked)}
                        </strong>
                      </div>
                    </div>

                    <div className="footnote pv-scope-note">
                      {dashboard.timezone
                        ? t(
                            "历史统计自动保留 {days} 天（{tz}）",
                            "History retained for {days} days ({tz})",
                            {
                              days: dashboard.retention_days || 90,
                              tz: dashboard.timezone,
                            },
                          )
                        : t(
                            "历史统计自动保留 {days} 天",
                            "History retained for {days} days",
                            { days: dashboard.retention_days || 90 },
                          )}
                    </div>
                  </div>

                  <div className="pv-hero-right">
                    <PrivacyTrendChart
                      series={dashboard.series}
                      windowKind={windowKind}
                    />
                  </div>
                </section>

                <PrivacySpectrumBar
                  categories={dashboard.categories}
                  totalHits={dashboard.total_hits}
                />

                <PrivacyBreakdown
                  dashboard={dashboard}
                  mode={privacy?.mode}
                  clearing={clearing}
                  clearError={clearError}
                  onClearStats={handleClearStats}
                />
              </>
            ) : null}
          </div>
        )}

        {modelUnavailable && privacySubtab !== "rules" && (
          <div className="msg-warn" role="alert">
            {t(
              "本地模型暂不可用，AI 输出读取受阻，替换明细可能尚未生成。",
              "Local model is unavailable. AI output reading is blocked and alias mappings may not be generated.",
            )}
            <button type="button" className="btn sm" onClick={() => requestSubtab("rules")}>
              {t("检查规则与模型", "Check rules & model")}
            </button>
          </div>
        )}

        {privacySubtab === "mappings" && (
          <PrivacyMappingsTab
            eventSeq={privacy?.event_seq ?? dashboard?.live_latest_seq ?? 0}
            modelUnavailable={modelUnavailable}
            mappingEpoch={privacy?.mapping_epoch ?? dashboard?.mapping_epoch ?? 0}
            onOpenRules={() => requestSubtab("rules")}
            visible={visible && privacySubtab === "mappings"}
            hosts={hosts ?? []}
            modelBackend={dashboard?.model_backend}
            processId={privacy?.process_id ?? dashboard?.process_id ?? ""}
            statsGeneration={
              privacy?.stats_generation ?? dashboard?.stats_generation ?? 0
            }
            activeEntities={
              privacy?.active_entities ?? dashboard?.mapper.entries ?? 0
            }
          />
        )}

        {privacySubtab === "rules" && (
          <div className="pv-rules-embedded">
            <PrivacyPanel
              visible={visible}
              hosts={hosts ?? []}
              saved={async () => {
                await refresh();
                await fetchStats(windowKind);
              }}
              guardScope="privacy"
              confirmDiscard={Boolean(pendingSubtab)}
              onConfirmDiscard={confirmSwitchSubtab}
              onCancelDiscard={() => setPendingSubtab(null)}
            />
          </div>
        )}
      </div>
    </div>
  );
}
