import { jobStatusTone } from "../features/jobs/jobFeedSummary";
import { jobName, labels } from "../api";
import { Icon } from "../shared/ui/Icon";
import { useI18n, message } from "../shared/i18n";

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
          <button
            type="button"
            className="link-btn subtle"
            onClick={() =>
              openHostTasks(activeHost.id, undefined, {
                returnHostId: activeSession?.hostId,
              })
            }
          >
            {t("全部记录", "All history")}
          </button>
        </div>
        {recentJobs.length ? (
          <div style={{ display: "flex", flexDirection: "column", gap: "2px" }}>
            {recentJobs.map((j) => (
              <button
                key={j.job_id}
                type="button"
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
              </button>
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
              style={{ display: "flex", flexDirection: "column", gap: "8px" }}
            >
              {conn?.state === "ready" && (
                <div className="insp-row">
                  <span className="muted">{t("连接 ID", "Connection ID")}</span>
                  <button
                    type="button"
                    className="link-btn subtle mono"
                    style={{ fontSize: "11px" }}
                    title={t("点击复制：{id}", "Click to copy: {id}", { id: conn.id })}
                    onClick={() => void copyText(conn.id, message("已复制连接 ID", "Copied connection ID"))}
                  >
                    {conn.id}
                  </button>
                </div>
              )}
              {activeTerm && (
                <div className="insp-row">
                  <span className="muted">{t("终端 ID", "Terminal ID")}</span>
                  <button
                    type="button"
                    className="link-btn subtle mono"
                    style={{ fontSize: "11px" }}
                    title={t("点击复制：{id}", "Click to copy: {id}", { id: activeTerm.id })}
                    onClick={() =>
                      void copyText(activeTerm.id, message("已复制终端 ID", "Copied terminal ID"))
                    }
                  >
                    {activeTerm.id}
                  </button>
                </div>
              )}
              {activeTerm?.bound_session && (
                <div className="insp-row">
                  <span className="muted">{t("AI 会话", "AI session")}</span>
                  <code
                    className="mono"
                    style={{ fontSize: "11px", color: "var(--ink-3)" }}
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
