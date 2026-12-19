import { memo, useEffect, useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import { useCoreDataStore } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/tabsStore";
import { formatDateLocale, useI18n } from "../../shared/i18n";
import { Button, ButtonBase, LinkButton } from "../../shared/ui/Controls";
import { useApprovalGrants } from "./useApprovalGrants";

const GrantCountdown = memo(function GrantCountdown({
  expiresAt,
}: {
  expiresAt: string;
}) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [expiresAt]);
  const sec = Math.max(0, Math.ceil((Date.parse(expiresAt) - now) / 1000));
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return (
    <span className="mono num">
      {String(m).padStart(2, "0")}:{String(s).padStart(2, "0")}
    </span>
  );
});

export function GrantStatus({ open, onOpenChange, onEscapeKeyDown }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onEscapeKeyDown: (event: KeyboardEvent) => void;
}) {
  const { t, locale } = useI18n();
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const { grants, isBusy, revokeGrant, revokeAll } = useApprovalGrants();

  useEffect(() => {
    if (open && grants.length === 0) onOpenChange(false);
  }, [open, grants.length, onOpenChange]);

  if (!grants.length) return null;
  const revokingAll = isBusy("grant:all");
  const singleGrant = grants.length === 1 ? grants[0] : undefined;
  const singleGrantHost = singleGrant ? hostMap.get(singleGrant.host_id) : undefined;
  const singleGrantRevoking = singleGrant ? isBusy(`grant:${singleGrant.host_id}`) : false;

  return (
    <span className="sf-grant-chip" role="status">
      <Popover.Root open={open} onOpenChange={onOpenChange}>
        <Popover.Trigger asChild>
          {singleGrant ? (
            <ButtonBase
              className="sf-btn warn"
              aria-label={t("临时免确认：{host}", "Temporary grant: {host}", {
                host: singleGrantHost?.name ?? singleGrant.host_id,
              })}
              title={t("临时免确认生效至 {time}，点击展开授权详情", "Temporary grant active until {time}; click for details", {
                time: new Date(singleGrant.expires_at).toLocaleTimeString(formatDateLocale(locale)),
              })}
            >
              <span>{t("免确认", "Auto-grant")}</span>
              <span className="sf-grant-host">
                {singleGrantHost?.name ?? singleGrant.host_id}
              </span>
              <GrantCountdown expiresAt={singleGrant.expires_at} />
            </ButtonBase>
          ) : (
            <ButtonBase
              className="sf-btn warn"
              aria-label={t("临时免确认（{n} 台主机）", "Temporary grants ({n} hosts)", { n: grants.length })}
              title={t("点击查看全部临时免确认授权并撤销", "View or revoke all temporary approval grants")}
            >
              <span>{t("免确认 · {n} 台", "Grants · {n}", { n: grants.length })}</span>
              <GrantCountdown expiresAt={grants[0].expires_at} />
              <span aria-hidden="true">▾</span>
            </ButtonBase>
          )}
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Content
            side="top"
            align="end"
            sideOffset={6}
            collisionPadding={8}
            className="popover-menu radix-popover-surface"
            style={{
              minWidth: "288px",
              maxWidth: "360px",
              maxHeight: "min(520px, calc(100vh - 80px))",
              overflowY: "auto",
            }}
            role="menu"
            aria-label={t("临时免确认授权列表", "Temporary approval grants")}
            onEscapeKeyDown={onEscapeKeyDown}
          >
            <div
              className="popover-head"
              style={{
                display: "flex",
                alignItems: "center",
                justifyContent: "space-between",
                gap: "var(--space-10)",
              }}
            >
              <span>{t("临时免确认授权（{n} 台主机）", "Temporary grants ({n} hosts)", { n: grants.length })}</span>
              {grants.length > 1 && (
                <LinkButton
                  tone="danger"
                  loading={revokingAll} disabled={grants.some(g => isBusy("grant:" + g.host_id))}
                  onClick={() => void revokeAll()}
                >
                  {revokingAll ? t("撤销中…", "Revoking…") : t("全部撤销", "Revoke all")}
                </LinkButton>
              )}
            </div>
            <div style={{ maxHeight: "260px", overflowY: "auto" }}>
              {grants.map((g) => {
                const h = hostMap.get(g.host_id);
                const revoking = isBusy(`grant:${g.host_id}`);
                return (
                  <div
                    key={g.id}
                    style={{
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "space-between",
                      gap: "var(--space-8)",
                      padding: "var(--space-6) var(--space-8)",
                      borderRadius: "var(--r-xs)",
                    }}
                  >
                    <LinkButton
                      tone="subtle"
                      style={{
                        minWidth: 0,
                        flex: 1,
                        justifyContent: "flex-start",
                        overflow: "hidden",
                        textOverflow: "ellipsis",
                        whiteSpace: "nowrap",
                      }}
                      title={t("截止 {time}，点击查看主机任务", "Until {time}; click to view host jobs", {
                        time: new Date(g.expires_at).toLocaleTimeString(formatDateLocale(locale)),
                      })}
                      onClick={() => {
                        onOpenChange(false);
                        openHostTasks(g.host_id);
                      }}
                    >
                      {h?.name ?? g.host_id}
                    </LinkButton>
                    <span style={{ color: "var(--warn)", fontSize: "var(--text-small)", flex: "none" }}>
                      <GrantCountdown expiresAt={g.expires_at} />
                    </span>
                    <Button
                      variant="danger" size="xs"
                      loading={revoking} disabled={revokingAll}
                      onClick={() => void revokeGrant(g.host_id)}
                    >
                      {revoking ? t("撤销中…", "Revoking…") : t("撤销", "Revoke")}
                    </Button>
                  </div>
                );
              })}
            </div>
          </Popover.Content>
        </Popover.Portal>
      </Popover.Root>
      {singleGrant && (
        <LinkButton
          tone="danger"
          loading={singleGrantRevoking} disabled={revokingAll}
          onClick={() => void revokeGrant(singleGrant.host_id)}
        >
          {singleGrantRevoking ? t("撤销中…", "Revoking…") : t("撤销", "Revoke")}
        </LinkButton>
      )}
      <span className="sf-sep" />
    </span>
  );
}
