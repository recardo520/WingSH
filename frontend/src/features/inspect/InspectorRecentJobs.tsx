import { ButtonBase, LinkButton } from "../../shared/ui/Controls";
import { jobStatusTone } from "../jobs";
import { jobName, labels } from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { useI18n, message } from "../../shared/i18n";

import type { SessionInspectorModel } from "./useSessionInspector";

export function InspectorRecentJobs({ model }: {
  model: Pick<SessionInspectorModel,
    "copyText"
    | "activeSession"
    | "activeHost"
    | "openHostTasks"
    | "recentJobs"
    | "conn"
    | "activeTerm"
  >;
}) {
  const { t } = useI18n();
  const {
    copyText,
    activeSession,
    activeHost,
    openHostTasks,
    recentJobs,
    conn,
    activeTerm,
  } = model;
  return (
    <>
      {/* Section 5: Recent Jobs */}
      <div className="insp-sec">
        <div className="insp-label">
          <span>{t("最近任务", "Recent jobs")}</span>
          <LinkButton
            tone="subtle"
            onClick={() =>
              openHostTasks(activeHost.id, undefined, {
                returnHostId: activeSession?.hostId,
              })
            }
          >
            {t("全部记录", "All history")}
          </LinkButton>
        </div>
        {recentJobs.length ? (
          <div style={{ display: "flex", flexDirection: "column", gap: "var(--space-2)" }}>
            {recentJobs.map((j) => (
              <ButtonBase
                key={j.job_id}
                className="srow"
                onClick={() =>
                  openHostTasks(activeHost.id, j.job_id, {
                    returnHostId: activeSession?.hostId,
                  })
                }
              >
                <span className={`sdot ${jobStatusTone(j)}`} />
                <span className="srow-label">{jobName(j)}</span>
                <span className="srow-meta">{jobStatusTone(j) === "verified" ? t("已人工核实", "Verified") : labels[j.state]}</span>
              </ButtonBase>
            ))}
          </div>
        ) : (
          <p className="footnote">{t("暂无执行记录", "No job history yet")}</p>
        )}
      </div>

      {(conn?.state === "ready" || activeTerm) && (
        <div className="insp-sec">
          <details className="disclosure" style={{ margin: 0 }}>
            <summary>
              <span>{t("技术标识", "Technical IDs")}</span>
              <Icon name="chevron" className="sm" />
            </summary>
            <div
              className="disclosure-body"
              style={{ display: "flex", flexDirection: "column", gap: "var(--space-8)" }}
            >
              {conn?.state === "ready" && (
                <div className="insp-row">
                  <span className="muted">{t("连接 ID", "Connection ID")}</span>
                  <LinkButton
                    tone="subtle" className="mono"
                    style={{ fontSize: "var(--text-small)" }}
                    title={t("点击复制：{id}", "Click to copy: {id}", { id: conn.id })}
                    onClick={() => void copyText(conn.id, message("已复制连接 ID", "Copied connection ID"))}
                  >
                    {conn.id}
                  </LinkButton>
                </div>
              )}
              {activeTerm && (
                <div className="insp-row">
                  <span className="muted">{t("终端 ID", "Terminal ID")}</span>
                  <LinkButton
                    tone="subtle" className="mono"
                    style={{ fontSize: "var(--text-small)" }}
                    title={t("点击复制：{id}", "Click to copy: {id}", { id: activeTerm.id })}
                    onClick={() =>
                      void copyText(activeTerm.id, message("已复制终端 ID", "Copied terminal ID"))
                    }
                  >
                    {activeTerm.id}
                  </LinkButton>
                </div>
              )}
              {activeTerm?.bound_session && (
                <div className="insp-row">
                  <span className="muted">{t("AI 会话", "AI session")}</span>
                  <code
                    className="mono"
                    style={{ fontSize: "var(--text-small)", color: "var(--ink-3)" }}
                  >
                    {activeTerm.bound_session}
                  </code>
                </div>
              )}
            </div>
          </details>
        </div>
      )}

    </>
  );
}
