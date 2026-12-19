import { useEffect, useState } from "react";
import { Icon } from "../../shared/ui/Icon";
import { tr } from "../../shared/i18n";

function formatRemaining(expiresAt?: string, nowMs = Date.now()) {
  if (!expiresAt) return "";
  const target = Date.parse(expiresAt);
  if (Number.isNaN(target) || target <= 0) return "";
  const sec = Math.max(0, Math.ceil((target - nowMs) / 1000));
  if (sec === 0) return tr("即将过期", "Expiring");
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  const clock = `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
  return clock;
}

export function ApprovalCountdown({ expiresAt }: { expiresAt?: string }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!expiresAt) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [expiresAt]);
  const remaining = formatRemaining(expiresAt, now);
  return remaining ? (
    <span
      className={`appr-countdown mono num${expiresAt && Date.parse(expiresAt) - now < 120000 ? " soon" : ""}`}
      role="timer"
      aria-label={tr("剩余审批时间", "Time left")}
      title={tr("剩余审批时间", "Time left")}
    >
      <Icon name="clock" />
      {remaining}
    </span>
  ) : null;
}
