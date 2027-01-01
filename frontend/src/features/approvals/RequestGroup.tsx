import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { useI18n } from "../../shared/i18n";
import { Button } from "../../shared/ui/Controls";

const RequestTime = createContext(0);

function RequestClock({ children }: { children: ReactNode }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return <RequestTime.Provider value={now}>{children}</RequestTime.Provider>;
}

export function RequestGroup({ label, count, hasError, children }: {
  label: string;
  count: number;
  hasError: boolean;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  useEffect(() => {
    if (hasError) setExpanded(true);
  }, [hasError]);

  return (
    <section className="global-alerts" aria-label={label}>
      {count > 1 && (
        <div className="global-alert warn">
          <strong className="global-alert-text" role="status">{label} · {count}</strong>
          <Button size="sm" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
            {expanded ? t("收起", "Collapse") : t("查看全部", "View all")}
          </Button>
        </div>
      )}
      {(count === 1 || expanded) && <RequestClock>{children}</RequestClock>}
    </section>
  );
}

export function RequestCountdown({ expiresAt }: { expiresAt: string }) {
  const { t } = useI18n();
  const now = useContext(RequestTime);
  const target = Date.parse(expiresAt);
  const seconds = Math.ceil((target - now) / 1000);
  if (!Number.isFinite(target) || target <= 0) return null;
  return <span className="request-countdown" aria-live="off">{seconds > 0
    ? t(" · 剩余 {n}s", " · {n}s left", { n: seconds })
    : t(" · 即将超时", " · Expiring")}</span>;
}
