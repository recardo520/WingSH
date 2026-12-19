import { useNavigationStore } from "../../app/state/stores/navigationStore";
import { AliasContextMenu } from "../../shared/ui/AliasContextMenu";
import { FileDiff } from "../files";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { EnvironmentList, RiskList, ScriptCode } from "./ScriptCode";

import type { LoadedJobDetail } from "./useJobDetail";
export function JobScriptPanel({ model }: {
  model: Pick<LoadedJobDetail,
    "copyText"
    | "hostMap"
    | "tab"
    | "shownEnv"
    | "detail"
    | "pendingApproval"
    | "toggleEnv"
  >;
}) {
  const { t, isEn } = useI18n();
  const {
    copyText,
    hostMap,
    tab,
    shownEnv,
    detail,
    pendingApproval,
    toggleEnv,
  } = model;
  return (
    <>
      {/* Script Tab */}
      <div
        id="panel-script"
        role="tabpanel"
        aria-labelledby="tab-script"
        style={{
          flex: 1,
          minHeight: 0,
          overflowY: "auto",
          display: tab === "script" ? "flex" : "none",
          flexDirection: "column",
        }}
      >
        {detail.restored_aliases ? (
          <div className="global-alert" role="status">
            <span style={{ color: "var(--live)" }}>
              {t(
                "已本地还原 {count} 处代号，以下为真实执行内容。",
                "Restored {count} local alias(es); actual execution content shown below.",
                { count: detail.restored_aliases },
              )}
              {detail.source_host_ids?.length
                ? t(" 来源主机：{hosts}", " Source hosts: {hosts}", {
                    hosts: detail.source_host_ids
                      .map((id) => hostMap.get(id)?.name ?? id)
                      .join(isEn ? ", " : "、"),
                  })
                : ""}
            </span>
          </div>
        ) : null}
        {pendingApproval && Boolean(detail.secret_review?.missing?.length) && (
          <p className="global-alert">{t("请在「AI 审批」中填写缺失的机密。", "Open AI Approvals to provide missing secrets.")}</p>
        )}
        {detail.execution.sudo_secret ? (
          <div className="global-alert"><code>sudo · root · {detail.execution.sudo_environment} / {detail.execution.sudo_secret}</code></div>
        ) : !detail.job.file_apply && (
          <div
            style={{
              padding: "var(--space-8) var(--space-16)",
              borderBottom: "1px solid var(--line)",
              display: "flex",
              flexWrap: "wrap",
              gap: "var(--space-12)",
              fontSize: "var(--text-small)",
              color: "var(--ink-3)",
            }}
          >
            <code className="mono">
              {detail.execution.interpreter || t("审计记录", "Audit record")}
            </code>
            <span>
              {t("目录", "Dir")}{" "}
              <code className="mono">{detail.execution.cwd || "—"}</code>
            </span>
            <span>
              {t("限时", "Timeout")}{" "}
              <code className="mono">
                {detail.execution.run_timeout_ms
                  ? `${detail.execution.run_timeout_ms / 1000}s`
                  : "—"}
              </code>
            </span>
            <span>{t("非交互执行", "Non-interactive")}</span>
          </div>
        )}
        {pendingApproval && !detail.job.file_apply && !detail.execution.sudo_secret && (
          <details
            className="disclosure"
            style={{ margin: "var(--space-10) var(--space-16) 0" }}
          >
            <summary>
              <span>
                {t(
                  "环境变量（默认遮盖 · {count} 项覆盖）",
                  "Environment variables (masked by default · {count} overrides)",
                  { count: detail.job.env_overrides?.length ?? 0 },
                )}
              </span>
              <Icon name="chevron" className="sm" />
            </summary>
            <div className="disclosure-body">
              <EnvironmentList
                env={detail.execution.env}
                overrides={detail.job.env_overrides}
                shown={shownEnv}
                toggle={toggleEnv}
              />
            </div>
          </details>
        )}
        {!detail.job.file_apply && <RiskList risks={detail.risks} />}
        {detail.job.file_apply ? (
          <AliasContextMenu onInspectAlias={(alias) => useNavigationStore.getState().openPrivacyMapping(alias, detail.job.host_id, { jobId: detail.job.job_id })} onCopySelection={(text) => void copyText(text, t("已复制选中内容", "Selection copied"))}>
            <div><FileDiff detail={detail} /></div>
          </AliasContextMenu>
        ) : (
          <ScriptCode script={detail.script} risks={detail.risks} />
        )}
      </div>

    </>
  );
}
