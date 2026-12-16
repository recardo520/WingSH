import { type Host } from "../../api";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";

import { getInspectOptions, ALL_INSPECT_KINDS } from "./hostFormOptions";
import type { HostFormModel } from "./useHostForm";

type HostPermissionFieldsProps = {
  model: Pick<HostFormModel,
    | "busy"
    | "policy"
    | "setPolicy"
    | "allowAIAutoConnect"
    | "setAllowAIAutoConnect"
    | "production"
    | "setProduction"
    | "inspectAllow"
    | "setInspectAllow"
    | "nonProductionChoices"
    | "initial"
  >;
};

export function HostPermissionFields({ model }: HostPermissionFieldsProps) {
  const { t } = useI18n();
  const inspectOptions = getInspectOptions();
  const {
    busy,
    policy,
    setPolicy,
    allowAIAutoConnect,
    setAllowAIAutoConnect,
    production,
    setProduction,
    inspectAllow,
    setInspectAllow,
    nonProductionChoices,
    initial,
  } = model;
  return (
    <section className="host-section">
      <div className="host-section-head">
        <span className="host-section-title">{t("AI 权限与安全", "AI Permissions & Safety")}</span>
      </div>

      <div className="field">
        <label htmlFor="host-policy">{t("AI 权限策略", "AI permission policy")}</label>
        <select
          id="host-policy"
          name="policy"
          value={policy}
          disabled={busy}
          onChange={(e) => {
            const next = e.target.value as Host["policy"];
            if (nonProductionChoices.current) delete nonProductionChoices.current.policy;
            setPolicy(next);
            if (next === "auto" && policy !== "auto") {
              if (nonProductionChoices.current) {
                delete nonProductionChoices.current.inspectAllow;
              }
              setAllowAIAutoConnect(true);
              setInspectAllow(ALL_INSPECT_KINDS);
            }
          }}
        >
          <option value="auto">{t("自动执行（推荐：交给 AI 处理）", "Auto-run (recommended: let AI handle it)")}</option>
          <option value="confirm">{t("逐条审批（每次操作由你确认）", "Ask every time (approve each action)")}</option>
          <option value="deny">{t("禁止 AI 操作", "AI disabled")}</option>
        </select>
      </div>

      <div className="inset-group">
        <label className="inset-row host-switch-row">
          <div className="host-row-copy">
            <div className="host-row-title">{t("标记为生产主机", "Mark as production host")}</div>
            <div className="host-row-sub">
              {t("启用更严格的安全确认与全局生产隐私保护", "Enables stricter confirmation prompts and global production privacy redaction")}
            </div>
          </div>
          <input
            name="production"
            type="checkbox"
            className="mac-switch-input"
            checked={production}
            disabled={busy}
            onChange={(e) => {
              const nextProd = e.target.checked;
              setProduction(nextProd);
              if (!initial) {
                if (nextProd) {
                  nonProductionChoices.current = {
                    policy,
                    inspectAllow: [...inspectAllow],
                  };
                  if (policy === "auto") {
                    setPolicy("confirm");
                  }
                  setInspectAllow([]);
                } else if (nonProductionChoices.current) {
                  const previous = nonProductionChoices.current;
                  if (previous.policy !== undefined) setPolicy(previous.policy);
                  if (previous.inspectAllow !== undefined) setInspectAllow(previous.inspectAllow);
                  nonProductionChoices.current = null;
                }
              }
            }}
          />
        </label>
        {policy !== "deny" && (
          <label className="inset-row host-switch-row">
            <div className="host-row-copy">
              <div className="host-row-title">{t("允许 AI 按需自动连接", "Allow AI on-demand auto-connect")}</div>
              {!allowAIAutoConnect && <div className="host-row-sub">
                {t("连接服务器前需要你确认。", "Connecting to the server requires your approval.")}
              </div>}
            </div>
            <input
              name="allow_ai_auto_connect"
              type="checkbox"
              className="mac-switch-input"
              checked={allowAIAutoConnect}
              disabled={busy}
              onChange={(e) => setAllowAIAutoConnect(e.target.checked)}
            />
          </label>
        )}

        {policy === "confirm" && <details className="host-card-disclosure">
          <summary className="host-card-summary">
            <span className="host-card-summary-left">
              <span className="host-row-title">{t("只读检查自动放行", "Auto-approve read-only inspections")}</span>
              <span className="host-row-sub-inline">{t("免逐条审批", "Skip approval")}</span>
            </span>
            <span className="host-card-summary-right">
              <span
                className={`host-count-pill ${
                  inspectAllow.length > 0
                    ? "accent"
                    : ""
                }`}
              >
                {t("已选 {count} 项", "{count} selected", { count: inspectAllow.length })}
              </span>
              <Icon name="chevron" className="sm" />
            </span>
          </summary>
          <div className="host-card-disclosure-body">
            <p className="footnote">
              {t(
                "允许 AI 直接查看选中的只读状态，未勾选项仍需经你确认；输出按全局设置脱敏。",
                "Allows AI to run the selected read-only checks without approval; unchecked items still require confirmation. Output is redacted per global settings.",
              )}
            </p>
            <div className="host-inspect-grid">
              {inspectOptions.map(([kind, label]) => (
                <label className="checkbox-row" key={kind}>
                  <input
                    type="checkbox"
                    checked={inspectAllow.includes(kind)}
                    disabled={busy}
                    onChange={(e) => {
                      if (nonProductionChoices.current) delete nonProductionChoices.current.inspectAllow;
                      setInspectAllow((prev) =>
                        e.target.checked
                          ? [...prev, kind]
                          : prev.filter((v) => v !== kind),
                      );
                    }}
                  />
                  <span>{label}</span>
                </label>
              ))}
            </div>
          </div>
        </details>}
      </div>

      {!initial && production && policy !== "auto" && nonProductionChoices.current && (
        <div className="msg-warn host-compact-msg" role="status">
          {nonProductionChoices.current.policy === "auto"
            ? t(
                "已自动切换为「逐条审批」并关闭只读放行；取消生产标记会恢复未手动修改的选项。",
                "Switched to Ask every time and disabled read-only auto-approval. Unchecking production restores options you have not manually changed.",
              )
            : t(
                "勾选时已关闭只读检查自动放行；取消生产标记会恢复未手动修改的选项。",
                "Read-only auto-approval was turned off. Unchecking production restores options you have not manually changed.",
              )}
        </div>
      )}
      {production && policy === "auto" && (
        <div className="msg-warn host-compact-msg" role="status">
          {t(
            "生产主机设为自动执行将允许 AI 无需逐条审批直接运行命令，请确认风险。",
            "Setting a production host to Auto-run allows AI to execute commands without per-command approval. Review the risk carefully.",
          )}
        </div>
      )}
    </section>
  );
}
