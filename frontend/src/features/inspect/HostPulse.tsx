import { type RefObject } from "react";
import {
  formatDateLocale,
  tr,
  translateBackendText,
  useI18n,
  type Locale,
} from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { formatBytes } from "../../shared/lib/format";
import { useStatusQuery } from "./useStatusQuery";

interface ParsedMetric {
  label: string;
  value: string;
  detail: string;
  percent?: number;
}

function clampPercent(n: number): number {
  if (!Number.isFinite(n)) return 0;
  return Math.max(0, Math.min(100, n));
}

function parseDarwinCPU(summary: string): ParsedMetric {
  const idleMatch = summary.match(/([\d.]+)%\s*idle/i);
  const userMatch = summary.match(/([\d.]+)%\s*user/i);
  const sysMatch = summary.match(/([\d.]+)%\s*sys/i);
  if (idleMatch) {
    const idle = parseFloat(idleMatch[1]);
    const used = clampPercent(100 - idle);
    const parts: string[] = [];
    if (userMatch) parts.push(tr("用户 {pct}%", "User {pct}%", { pct: userMatch[1] }));
    if (sysMatch) parts.push(tr("系统 {pct}%", "Sys {pct}%", { pct: sysMatch[1] }));
    parts.push(tr("空闲 {pct}%", "Idle {pct}%", { pct: idleMatch[1] }));
    return {
      label: "CPU",
      value: `${used.toFixed(1)}%`,
      detail: parts.join(" · "),
      percent: used,
    };
  }
  return { label: "CPU", value: tr("已采样", "Sampled"), detail: summary };
}

function parseDarwinMemory(totalBytes: number, stats: string): ParsedMetric {
  const pageSizeMatch = stats.match(/page size of (\d+) bytes/i);
  const pageSize = pageSizeMatch ? Number(pageSizeMatch[1]) : 4096;
  const pageCount = (label: string): number => {
    const re = new RegExp(`${label}:\\s*(\\d+)`, "i");
    const m = stats.match(re);
    return m ? Number(m[1]) : 0;
  };
  const freePages =
    pageCount("Pages free") +
    pageCount("Pages inactive") +
    pageCount("Pages speculative") +
    pageCount("Pages purgeable");
  if (totalBytes > 0 && freePages > 0) {
    const avail = Math.min(totalBytes, freePages * pageSize);
    const used = Math.max(0, totalBytes - avail);
    const pct = clampPercent((used / totalBytes) * 100);
    return {
      label: tr("内存", "Memory"),
      value: `${pct.toFixed(1)}%`,
      detail: tr("{used} / {total} · 可用 {avail}", "{used} / {total} · Avail {avail}", {
        used: formatBytes(used),
        total: formatBytes(totalBytes),
        avail: formatBytes(avail),
      }),
      percent: pct,
    };
  }
  return {
    label: tr("内存", "Memory"),
    value: formatBytes(totalBytes),
    detail: tr("总内存（macOS vm_stat）", "Total memory (macOS vm_stat)"),
  };
}

function parsePulseMetrics(text?: string): ParsedMetric[] | null {
  if (!text) return null;
  const trimmed = text.trim();
  if (!trimmed.startsWith("{")) return null;
  let parsed: Record<string, unknown>;
  try {
    parsed = JSON.parse(trimmed) as Record<string, unknown>;
  } catch {
    return null;
  }
  const data = (parsed.data ?? parsed) as Record<string, unknown> | undefined;
  if (!data || typeof data !== "object") return null;

  const metrics: ParsedMetric[] = [];

  const cpu = data.cpu as Record<string, unknown> | undefined;
  if (cpu && typeof cpu === "object") {
    if (typeof cpu.usage_percent === "number") {
      const pct = clampPercent(cpu.usage_percent);
      metrics.push({
        label: "CPU",
        value: `${pct.toFixed(1)}%`,
        detail:
          typeof cpu.interval_ms === "number"
            ? tr("{ms} ms 瞬时采样", "{ms} ms sample", { ms: cpu.interval_ms })
            : tr("瞬时使用率", "Instant usage"),
        percent: pct,
      });
    } else if (typeof cpu.summary === "string" && cpu.summary.trim()) {
      metrics.push(parseDarwinCPU(cpu.summary.trim()));
    }
  }

  const mem = data.memory as Record<string, unknown> | undefined;
  if (mem && typeof mem === "object" && typeof mem.total_bytes === "number") {
    const total = mem.total_bytes;
    if (typeof mem.available_bytes === "number" && total > 0) {
      const avail = Math.max(0, Math.min(total, mem.available_bytes));
      const used = Math.max(0, total - avail);
      const pct = clampPercent((used / total) * 100);
      metrics.push({
        label: tr("内存", "Memory"),
        value: `${pct.toFixed(1)}%`,
        detail: tr("{used} / {total} · 可用 {avail}", "{used} / {total} · Avail {avail}", {
          used: formatBytes(used),
          total: formatBytes(total),
          avail: formatBytes(avail),
        }),
        percent: pct,
      });
    } else if (typeof mem.page_statistics === "string") {
      metrics.push(parseDarwinMemory(total, mem.page_statistics));
    } else {
      metrics.push({
        label: tr("内存", "Memory"),
        value: formatBytes(total),
        detail: tr("物理总内存", "Total physical memory"),
      });
    }
  }

  const disk = data.disk as Record<string, unknown> | undefined;
  if (
    disk &&
    typeof disk === "object" &&
    typeof disk.total_bytes === "number" &&
    typeof disk.available_bytes === "number"
  ) {
    const total = disk.total_bytes;
    const avail = Math.max(0, Math.min(total, disk.available_bytes));
    const used = Math.max(0, total - avail);
    const pct = total > 0 ? clampPercent((used / total) * 100) : 0;
    const mount = typeof disk.mount === "string" && disk.mount ? disk.mount : "/";
    metrics.push({
      label: tr("根分区 ({mount})", "Root disk ({mount})", { mount }),
      value: `${pct.toFixed(1)}%`,
      detail: tr("{used} / {total} · 可用 {avail}", "{used} / {total} · Avail {avail}", {
        used: formatBytes(used),
        total: formatBytes(total),
        avail: formatBytes(avail),
      }),
      percent: pct,
    });
  }

  return metrics.length > 0 ? metrics : null;
}

function formatSampleTime(iso: string | undefined, locale: Locale): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleTimeString(formatDateLocale(locale), {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

function barTone(percent?: number): string {
  if (percent == null) return "";
  if (percent >= 92) return "danger";
  if (percent >= 75) return "warn";
  return "";
}

export function HostPulse({
  connectionID,
  visible = true,
  guardRef,
}: {
  connectionID: string;
  visible?: boolean;
  guardRef?: RefObject<{ dirty: boolean; busy: boolean }>;
}) {
  const { t, locale } = useI18n();
  const { data: result, busy, error, refresh: sample } = useStatusQuery(
    "Pulse", [{ connection_id: connectionID }], Boolean(connectionID), visible,
  );
  if (guardRef) guardRef.current = { dirty: false, busy };

  const metrics = result?.state === "ok" ? parsePulseMetrics(result.text) : null;
  const fallbackText =
    result && !metrics
      ? result.state === "ok"
        ? result.text || result.message || ""
        : ""
      : "";
  const noticeText =
    result && result.state !== "ok"
      ? result.message || result.text || result.state
      : "";

  return (
    <section className="inset-group ops-form pulse-card">
      <div className="inset-block">
        <div className="pulse-head">
          <div className="pulse-head-left">
            <strong style={{ fontSize: "13px" }}>{t("服务器即时状态", "Live Server Status")}</strong>
            {busy ? (
              <span className="pulse-stamp">{t("正在获取状态…", "Sampling status…")}</span>
            ) : result?.sampled_at ? (
              <span className="pulse-stamp mono">
                {t("更新于 {time}", "Updated {time}", {
                  time: formatSampleTime(result.sampled_at, locale),
                })}
              </span>
            ) : (
              <span className="pulse-stamp">
                {t("CPU、内存与根分区实时快照", "Live snapshot of CPU, memory, and root disk")}
              </span>
            )}
          </div>
          <button
            type="button"
            className="btn sm"
            aria-label={t("采样 CPU / 内存 / 根分区", "Sample CPU / Memory / Root disk")}
            disabled={busy || !connectionID}
            onClick={() => void sample()}
          >
            <Icon name="refresh" className="sm" />
            <span>{busy ? t("刷新中…", "Refreshing…") : t("刷新", "Refresh")}</span>
          </button>
        </div>

        {error && (
          <p className="msg-error" role="alert" style={{ margin: "10px 0 0" }}>
            {translateBackendText(error, locale)}
          </p>
        )}

        {noticeText && !error && (
          <p className="msg-notice" role="status" style={{ margin: "10px 0 0" }}>
            {translateBackendText(noticeText, locale)}
          </p>
        )}

        {metrics && <MetricGrid metrics={metrics} />}

        {fallbackText && (
          <pre className="mono pulse-fallback" style={{ whiteSpace: "pre-wrap" }}>
            {fallbackText}
          </pre>
        )}

        {!connectionID && !result && !error && (
          <p className="footnote" style={{ margin: "8px 0 0" }}>
            {t("连接主机后自动显示 CPU、内存与根分区用量。", "CPU, memory, and root disk usage will appear automatically once connected.")}
          </p>
        )}
      </div>
    </section>
  );
}

function MetricGrid({ metrics }: { metrics: ParsedMetric[] }) {
  const { t } = useI18n();
  return (
    <div className="pulse-grid" aria-label={t("服务器资源指标", "Server resource metrics")}>
      {metrics.map((metric) => (
        <div key={metric.label} className="pulse-metric">
          <div className="pulse-metric-top">
            <span className="pulse-metric-label">{metric.label}</span>
            <span className="pulse-metric-val mono">{metric.value}</span>
          </div>
          {metric.percent != null && (
            <div className="pulse-bar" aria-hidden="true">
              <div className={`pulse-bar-fill ${barTone(metric.percent)}`} style={{ width: `${metric.percent}%` }} />
            </div>
          )}
          <div className="pulse-metric-detail mono">{metric.detail}</div>
        </div>
      ))}
    </div>
  );
}
