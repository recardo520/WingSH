import { Toolbar } from "../../shared/patterns";
import { Button, Checkbox, LinkButton, Segment, SegmentedControl } from "../../shared/ui/Controls";
import { desktopCall, inspectionKindLabel } from "../../api";
import { Switch } from "../../shared/ui/Switch";
import { formatDateLocale, useI18n, message } from "../../shared/i18n";

import type { SessionInspectorModel } from "./useSessionInspector";
export const INSPECT_OPTIONS = [
  ["disk", "磁盘", "Disk"],
  ["memory", "内存", "Memory"],
  ["service", "服务状态", "Services"],
  ["pulse", "CPU 与系统负载", "CPU & load"],
  ["logs", "业务日志（敏感）", "App logs (sensitive)"],
  ["processes", "进程信息（敏感）", "Processes (sensitive)"],
  ["containers", "容器信息（敏感）", "Containers (sensitive)"],
] as const;

export function InspectorPolicy({ model }: {
  model: Pick<SessionInspectorModel,
    "action"
    | "busyKeys"
    | "pushToast"
    | "activeHost"
    | "confirmAuto"
    | "setConfirmAuto"
    | "grantMinutes"
    | "setGrantMinutes"
    | "grantScope"
    | "setGrantScope"
    | "inspectKinds"
    | "setInspectKinds"
    | "confirmGrant"
    | "setConfirmGrant"
    | "now"
    | "grant"
    | "busy"
    | "toggleAutoConnect"
    | "setPolicy"
  >;
}) {
  const { t, locale, isEn } = useI18n();
  const {
    action,
    busyKeys,
    pushToast,
    activeHost,
    confirmAuto,
    setConfirmAuto,
    grantMinutes,
    setGrantMinutes,
    grantScope,
    setGrantScope,
    inspectKinds,
    setInspectKinds,
    confirmGrant,
    setConfirmGrant,
    now,
    grant,
    busy,
    toggleAutoConnect,
    setPolicy,
  } = model;
  return (
    <>
      {/* Section 3: AI Policy & Temporary Approval Grant */}
      <div className="insp-sec">
        <div className="insp-label">
          <span>{t("AI 操作策略", "AI policy")}</span>
        </div>
        <SegmentedControl className="full" role="group" aria-label={t("AI 操作策略", "AI policy")}>
          {(
            [
              ["deny", t("禁止 AI", "AI disabled")],
              ["confirm", t("逐条审批", "Ask by default")],
              ["auto", t("自动执行", "Auto-run")],
            ] as const
          ).map(([val, text]) => (
            <Segment
              key={val}
              disabled={busy}
              aria-pressed={activeHost.policy === val}
              onClick={() => setPolicy(val)}
            >
              {text}
            </Segment>
          ))}
        </SegmentedControl>
        {activeHost.policy === "confirm" && !!activeHost.inspect_allow?.length && (
          <p className="footnote">
            {t("已自动放行 {count} 项只读检查，可在主机配置中调整。",
              "Read-only checks with automatic approval ({count}) can be changed in host settings.",
              { count: activeHost.inspect_allow.length })}
          </p>
        )}
        {activeHost.policy !== "deny" && <div className="insp-row" style={{ marginTop: "var(--space-2)" }}>
          <span>{t("允许 AI 按需自动连接", "Allow AI on-demand auto-connect")}</span>
          <Switch
            label={t("允许 AI 按需自动连接", "Allow AI on-demand auto-connect")}
            checked={Boolean(activeHost.allow_ai_auto_connect)}
            disabled={busy}
            onChange={() => toggleAutoConnect()}
          />
        </div>}
        {activeHost.policy !== "deny" && !activeHost.allow_ai_auto_connect && (
          <p className="footnote">{t("连接服务器前需要你确认。", "Connecting to the server requires your approval.")}</p>
        )}
        {confirmAuto && (
          <div className="msg-warn" style={{ margin: 0 }}>
            <div>
              {t(
                "生产主机开启自动执行将跳过逐条审批，确认开启？",
                "Enabling Auto-run on a production host skips command-by-command approval. Continue?",
              )}
            </div>
            <Toolbar layout="inline" style={{ marginTop: "var(--space-6)" }}>
              <Button
                size="sm"
                onClick={() => setConfirmAuto(false)}
              >
                {t("取消", "Cancel")}
              </Button>
              <Button
                variant="danger" size="sm"
                onClick={() => setPolicy("auto")}
              >
                {t("确认开启", "Enable anyway")}
              </Button>
            </Toolbar>
          </div>
        )}

        {(activeHost.policy === "confirm" || grant) && (
          <details
            className="disclosure"
            open={Boolean(grant) || confirmGrant}
            onToggle={(e) => {
              if (!grant) setConfirmGrant(e.currentTarget.open);
            }}
          >
            <summary>{t("限时免确认", "Temporary grant")}</summary>
            {grant ? (
              <>
                <div className="insp-row" style={{ marginTop: "var(--space-4)" }}>
                  <LinkButton
                    tone="danger"
                    loading={busyKeys.has(`grant:${activeHost.id}`)}
                    onClick={() =>
                      void action(`grant:${activeHost.id}`, async () => {
                        await desktopCall("RevokeApprovalGrant", activeHost.id);
                        pushToast(message("已撤销临时免确认", "Revoked temporary grant"), "warn");
                      })
                    }
                  >
                    {grant.capabilities?.length
                      ? t("仅巡检生效中 · 立即撤销", "Inspect only · Revoke")
                      : t("生效中 · 立即撤销", "Active · Revoke")}
                  </LinkButton>
                </div>
                <p
                  className="footnote"
                  style={{ margin: "var(--space-2) 0 0", color: "var(--warn)" }}
                >
                  {grant.capabilities?.length
                    ? t("仅巡检：{kinds} · ", "Inspect only: {kinds} · ", {
                        kinds: grant.capabilities.map((k) => inspectionKindLabel(k)).join(" / "),
                      })
                    : t("AI 命令与文件变更 · ", "AI commands & file changes · ")}
                  {t("生效至 {time}（剩余 {min} 分钟）", "Active until {time} ({min} min left)", {
                    time: new Date(grant.expires_at).toLocaleTimeString(formatDateLocale(locale)),
                    min: Math.max(0, Math.ceil((Date.parse(grant.expires_at) - now) / 60000)),
                  })}
                </p>
              </>
            ) : activeHost.policy === "confirm" ? (
              <div className="msg-warn" style={{ margin: "var(--space-6) 0 0" }}>
                <div
                  style={{
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    gap: "var(--space-8)",
                    flexWrap: "wrap",
                  }}
                >
                  <SegmentedControl role="group" aria-label={t("授权范围", "Grant scope")}>
                    <Segment
                      aria-pressed={grantScope === "all"}
                      onClick={() => setGrantScope("all")}
                    >
                      {t("全部操作", "All actions")}
                    </Segment>
                    <Segment
                      aria-pressed={grantScope === "inspect"}
                      onClick={() => setGrantScope("inspect")}
                    >
                      {t("仅只读巡检", "Read-only inspect")}
                    </Segment>
                  </SegmentedControl>
                  <SegmentedControl role="group" aria-label={t("授权时长", "Grant duration")}>
                    <Segment
                      aria-pressed={grantMinutes === 15}
                      onClick={() => setGrantMinutes(15)}
                    >
                      15m
                    </Segment>
                    <Segment
                      aria-pressed={grantMinutes === 30}
                      onClick={() => setGrantMinutes(30)}
                    >
                      30m
                    </Segment>
                  </SegmentedControl>
                </div>
                {grantScope === "inspect" ? (
                  <div style={{ marginTop: "var(--space-8)" }}>
                    <p className="footnote" style={{ margin: "0 0 var(--space-6)" }}>
                      {t(
                        "自动放行勾选的只读检查。交互终端单独授权。",
                        "Auto-approve the selected read-only checks. Interactive terminals require separate authorization.",
                      )}
                    </p>
                    <div
                      style={{
                        display: "grid",
                        gridTemplateColumns: "repeat(2, minmax(0, 1fr))",
                        gap: "var(--space-4) var(--space-8)",
                        fontSize: "var(--text-small)",
                      }}
                    >
                      {INSPECT_OPTIONS.map(([kind, labelZh, labelEn]) => (
                        <label
                          key={kind}
                          style={{
                            display: "inline-flex",
                            alignItems: "center",
                            gap: "var(--space-6)",
                            cursor: "pointer",
                          }}
                        >
                          <Checkbox
                            checked={inspectKinds.includes(kind)}
                            onChange={(e) =>
                              setInspectKinds((v) =>
                                e.target.checked
                                  ? [...v, kind]
                                  : v.filter((k) => k !== kind),
                              )
                            }
                          />
                          <span>{isEn ? labelEn : labelZh}</span>
                        </label>
                      ))}
                    </div>
                  </div>
                ) : (
                  <p className="footnote" style={{ margin: "var(--space-6) 0 0" }}>
                    {t(
                      "授权期间 AI 可在该主机自动执行新提交的命令、巡检与文件变更。交互终端单独授权；授权在到期或应用重启时结束。",
                      "While authorized, AI can automatically run newly submitted commands, inspections, and file changes on this host. Interactive terminals require separate authorization. The grant ends at expiry or app restart.",
                    )}
                  </p>
                )}
                <Toolbar layout="inline" style={{ marginTop: "var(--space-8)" }}>
                  <Button
                    size="sm"
                    onClick={() => setConfirmGrant(false)}
                  >
                    {t("取消", "Cancel")}
                  </Button>
                  <Button
                    variant="primary" size="sm"
                    disabled={
                      busyKeys.has(`grant:${activeHost.id}`) ||
                      (grantScope === "inspect" && inspectKinds.length === 0)
                    }
                    onClick={() => {
                      setConfirmGrant(false);
                      if (grantScope === "inspect") {
                        const chosen = [...inspectKinds];
                        void action(`grant:${activeHost.id}`, async () => {
                          await desktopCall(
                            "SetInspectionGrant",
                            activeHost.id,
                            chosen,
                            grantMinutes,
                          );
                          pushToast(
                            message("已授予所选巡检 {min} 分钟临时授权", "Granted selected inspections for {min} min", {
                              min: grantMinutes,
                            }),
                            "warn",
                          );
                        });
                      } else {
                        void action(`grant:${activeHost.id}`, async () => {
                          await desktopCall(
                            "SetApprovalGrant",
                            activeHost.id,
                            grantMinutes,
                          );
                          pushToast(
                            message("已授予 {min} 分钟临时免确认", "Granted temporary auto-approval for {min} min", {
                              min: grantMinutes,
                            }),
                            "warn",
                          );
                        });
                      }
                    }}
                  >
                    {grantScope === "inspect"
                      ? t("授予所选巡检 {min} 分钟", "Grant selected ({min}m)", { min: grantMinutes })
                      : t("确认授予 {min} 分钟", "Grant for {min}m", { min: grantMinutes })}
                  </Button>
                </Toolbar>
              </div>
            ) : null}
          </details>
        )}
      </div>

    </>
  );
}
