import { useEffect, useState } from "react";
import type { PrivacyAirlockEvent } from "../../api";
import { useAirlockStore } from "../../app/state/coreStore";
import { Icon } from "../../shared/ui/Icon";
import { tr, useI18n } from "../../shared/i18n";
import { AirlockLark } from "./AirlockLark";
import { AirlockPrism, Refraction } from "./AirlockPrism";
import { categoryMeta, denyReasonLabel, engineLabel } from "./privacyLabels";

const maxFlights = 3;

interface PacketSpec {
  dir: "out" | "in" | "reject";
  tag: string;
  beforeText: string;
  afterText?: string;
  color: string;
  caption: string;
}

function specFromEvent(ev: PrivacyAirlockEvent, modelBackend?: string): PacketSpec {
  const host = ev.host_name || ev.host_id || tr("受保护主机", "Protected host");
  if (ev.direction === "reject") {
    const info = denyReasonLabel(ev.reason);
    return {
      dir: "reject",
      tag: tr("边界拒还 · {tag}", "Guard blocked · {tag}", { tag: info.tag }),
      beforeText: info.tag,
      color: "var(--danger)",
      caption: tr("{host}：{desc}", "{host}: {desc}", {
        host,
        desc: info.desc,
      }),
    };
  }
  if (ev.direction === "in") {
    const count = Math.max(1, ev.count);
    return {
      dir: "in",
      tag: tr("安全还原 ×{n}", "Safe restore ×{n}", { n: count }),
      beforeText: `sx-… ×${count}`,
      afterText: tr("本机还原 ✓", "Restored locally ✓"),
      color: "var(--pv-emerald)",
      caption: tr(
        "{host}：AI 引用的 {n} 个代号已由本机安全还原并受理",
        "{host}: {n} alias(es) referenced by AI were safely restored locally.",
        { host, n: count },
      ),
    };
  }
  const count = Math.max(1, ev.count);
  const cat = categoryMeta(ev.category);
  const eng = engineLabel(ev.engine, modelBackend);
  return {
    dir: "out",
    tag: `${eng} · ${cat.label}`,
    beforeText: `${cat.label} ×${count}`,
    afterText: `${count} × ${tr("安全代号", "Safe alias")}`,
    color: ev.engine === "model" ? "var(--pv-violet)" : cat.color,
    caption: tr(
      "{host}：{eng} 拦截 {n} 项{cat}，已替换为安全代号后交付 AI",
      "{host}: {eng} redacted {n} {cat} item(s) with safe aliases before delivering to AI.",
      { host, eng, n: count, cat: cat.label },
    ),
  };
}

function FlightLane({ direction }: { direction: "in" | "out" }) {
  const arcs = ["entry", "exit"].map((side) => (
    <div className={`pv-arc pv-${side}`} key={side}>
      <svg viewBox="0 0 6 1" preserveAspectRatio="none">
        <path d="M0 1C1 1 2 0 3 0S5 1 6 1" vectorEffect="non-scaling-stroke" />
      </svg>
      <i />
    </div>
  ));
  return (
    <div className={`pv-lane pv-lane-${direction}`}>
      {arcs}
      <div className="pv-stream">{arcs}</div>
    </div>
  );
}

function Flight({ spec, onFinish }: { spec: PacketSpec | null; onFinish: () => void }) {
  const fromRight = spec?.dir === "out";
  const start = fromRight ? "right" : "left";
  const end = fromRight ? "left" : "right";
  return (
    <div className={spec ? "pv-packet" : "pv-rest"} data-flight={spec?.dir} aria-hidden="true">
      <FlightLane direction="in" />
      <FlightLane direction="out" />
      <div className={`pv-route pv-from-${start}`}>
        {spec && <Refraction blocked={spec.dir === "reject"} />}
        <div className="pv-flight" onAnimationEnd={(e) => {
          if (spec && e.target === e.currentTarget) onFinish();
        }}>
          <div className="pv-heading">
            <AirlockLark flying={!!spec} />
          </div>
        </div>
        {spec && <span className="pv-code pv-source">{fromRight ? "{…}" : ">_"}</span>}
        {spec?.afterText && <span className="pv-code pv-result">{fromRight ? "sx-…" : ">_"}</span>}
      </div>
      <AirlockPrism />
      {spec && (
        <>
          <span className={`pv-leg pv-approach pv-${start}`} style={{ color: fromRight ? spec.color : undefined }}>
            {spec.beforeText}
          </span>
          {spec.afterText && (
            <span className={`pv-leg pv-release pv-${end}`} style={{ color: fromRight ? undefined : spec.color }}>
              {spec.afterText}
            </span>
          )}
        </>
      )}
    </div>
  );
}

export function PrivacyAirlock({
  visible,
  enabled,
  processId,
  generation,
  liveEvents,
  liveOldestSeq,
  liveLatestSeq,
  modelBackend,
  protectedHosts,
}: {
  visible: boolean;
  enabled: boolean;
  processId: string;
  generation: number;
  liveEvents: PrivacyAirlockEvent[];
  liveOldestSeq: number;
  liveLatestSeq: number;
  modelBackend?: string;
  protectedHosts: number;
}) {
  const { t } = useI18n();
  const airlockCursor = useAirlockStore((s) => s.airlockCursor);
  const advanceAirlockCursor = useAirlockStore((s) => s.advanceAirlockCursor);
  const [packets, setPackets] = useState<PrivacyAirlockEvent[]>([]);
  const [motionAllowed, setMotionAllowed] = useState(
    () => !document.hidden && !window.matchMedia("(prefers-reduced-motion: reduce)").matches,
  );
  const [lastEvent, setLastEvent] = useState<PrivacyAirlockEvent | null>(null);
  const [gapInfo, setGapInfo] = useState<{ count: number; fast: boolean } | null>(
    null,
  );
  const armed = enabled && visible && motionAllowed;
  const flight = armed ? packets[0] : undefined;
  const active = !!flight;

  const displayedEvent = flight ?? lastEvent;
  const currentSpec = displayedEvent ? specFromEvent(displayedEvent, modelBackend) : null;

  const statusTag = enabled ? t("在线守护", "Active protection") : t("保护已暂停", "Protection paused");
  const statusColor = !enabled ? "var(--ink-3)" : currentSpec?.color ?? "var(--pv-blue)";
  const caption = !enabled
    ? t("开启隐私保护后，敏感信息将在本机处理", "Enable privacy protection to process sensitive data locally.")
    : currentSpec?.caption ?? t("等待新的脱敏或还原请求", "Waiting for redaction or restore requests.");
  const gapNote = gapInfo
    ? gapInfo.fast
      ? t(
          "已合并 {n} 条高速脱敏动作",
          "Merged {n} high-rate redaction events",
          { n: gapInfo.count },
        )
      : t("已合并 {n} 条脱敏动作", "Merged {n} redaction events", {
          n: gapInfo.count,
        })
    : "";

  useEffect(() => {
    const motion = window.matchMedia("(prefers-reduced-motion: reduce)");
    const update = () => setMotionAllowed(!document.hidden && !motion.matches);
    motion.addEventListener("change", update);
    document.addEventListener("visibilitychange", update);
    return () => {
      motion.removeEventListener("change", update);
      document.removeEventListener("visibilitychange", update);
    };
  }, []);

  useEffect(() => {
    setLastEvent(null);
    setGapInfo(null);
  }, [enabled, processId, generation]);

  useEffect(() => {
    setPackets([]);
  }, [armed, processId, generation]);

  // Consume newly arrived real airlock events strictly using shared (processId, generation, lastSeq).
  useEffect(() => {
    if (!processId || liveLatestSeq === 0) {
      if (processId && (airlockCursor.processId !== processId || airlockCursor.generation !== generation)) {
        advanceAirlockCursor(processId, generation, 0);
        setGapInfo(null);
      }
      return;
    }

    const sameSession =
      airlockCursor.processId === processId &&
      airlockCursor.generation === generation;
    const prevSeq = sameSession ? airlockCursor.lastSeq : 0;

    if (liveLatestSeq <= prevSeq) return;

    // On initial mount of a process with historical events already in the ring,
    // advance cursor cleanly without replaying stale old events unless user stays live.
    if (!sameSession) {
      advanceAirlockCursor(processId, generation, liveLatestSeq);
      const latest = liveEvents[liveEvents.length - 1];
      if (enabled && latest) {
        setLastEvent(latest);
      }
      setGapInfo(null);
      return;
    }

    const dropped =
      liveOldestSeq > 0 && prevSeq + 1 < liveOldestSeq
        ? liveOldestSeq - (prevSeq + 1)
        : 0;
    const fresh = liveEvents.filter((e) => e.seq > prevSeq);
    advanceAirlockCursor(processId, generation, liveLatestSeq);

    const merged = dropped + Math.max(0, packets.length + fresh.length - maxFlights);
    setGapInfo(merged ? { count: merged, fast: dropped > 0 } : null);

    if (!enabled || !visible || fresh.length === 0) return;
    setLastEvent(fresh[fresh.length - 1]);
    if (!armed) return;

    // One bird carries one event. Keep the flight in progress and only the newest waiting events.
    setPackets((current) => current.length
      ? [current[0], ...current.slice(1).concat(fresh).slice(1 - maxFlights)]
      : fresh.slice(-maxFlights));
  }, [
    visible,
    processId,
    generation,
    liveEvents,
    packets.length,
    liveOldestSeq,
    liveLatestSeq,
    airlockCursor,
    advanceAirlockCursor,
    enabled,
    armed,
  ]);

  return (
    <section
      className={`pv-stage ${armed ? "is-armed" : ""} ${enabled ? "" : "is-paused"}`}
      aria-label={t("本地脱敏引擎", "Local redaction engine")}
      data-airlock-armed={armed ? "true" : "false"}
      data-airlock-active={active ? "true" : "false"}
    >
      <div className="pv-stage-head">
        <span className="pv-section-title">{t("本地脱敏引擎", "Local redaction engine")}</span>
        <span className="pv-live">
          <i className="pv-dot" style={{ background: enabled ? "var(--pv-emerald)" : "var(--ink-4)" }} />
          {statusTag}
        </span>
        {gapNote && <span className="footnote">{gapNote}</span>}
      </div>

      <div className="pv-airlock-track">
        <div className="pv-node pv-left">
          <svg viewBox="0 0 40 40" className="pv-device" aria-hidden="true">
            <rect x="3" y="6" width="34" height="28" rx="5.5" />
            <path d="m10.5 14.5 6.5 5.6-6.5 5.6" strokeWidth="2.65" />
            <path className="pv-cursor" d="M21 25.5h8" stroke="var(--pv-blue)" strokeWidth="2.65" />
          </svg>
          <strong>AI Agent</strong>
        </div>
        <div className="pv-node pv-engine">
          <strong>Wing<b>SH</b></strong>
          <span>{t("本机隐私检测", "Local inspection")}</span>
        </div>
        <div className="pv-node pv-right">
          <svg className="pv-device" viewBox="0 0 40 40" aria-hidden="true">
            <rect x="3.5" y="5.5" width="33" height="12" rx="3.6" />
            <rect x="3.5" y="22.5" width="33" height="12" rx="3.6" />
            <path d="M9.5 11.5h8m-8 17h8" />
            <g stroke={enabled && protectedHosts ? "var(--pv-emerald)" : "var(--ink-4)"} strokeWidth="3.4">
              <path d="M29.8 11.5h.1" />
              <path className="pv-led" d="M29.8 28.5h.1" />
            </g>
          </svg>
          <strong>{t("远端主机", "Remote hosts")}</strong>
          <span>{t("{n} 台受保护", "{n} protected", { n: protectedHosts })}</span>
        </div>
        <Flight
          key={flight?.seq ?? "idle"}
          spec={active ? currentSpec : null}
          onFinish={() => setPackets((current) => current.slice(1))}
        />
      </div>

      <div className="pv-stage-foot">
        <span className="pv-event" style={{ color: statusColor }}>
          <Icon name="shield" className="sm" />
          {enabled ? currentSpec?.tag ?? t("待机", "Standby") : t("未开启", "Off")}
        </span>
        <span className="pv-stage-caption">{caption}</span>
      </div>
    </section>
  );
}
