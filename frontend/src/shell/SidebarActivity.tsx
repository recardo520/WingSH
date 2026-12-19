import { ButtonBase } from "../shared/ui/Controls";
import { useNavigationStore } from "../app/state/tabsStore";
import { jobFeedSummary, jobStatusTone } from "../features/jobs";
import { jobName } from "../api";
import { dateBucketLabel } from "../shared/lib/timeGroups";
import { useI18n } from "../shared/i18n";
import type { SidebarTreeModel } from "./useSidebarTree";

export function SidebarActivity({ model }: { model: Pick<SidebarTreeModel,
  | "activityGroups"
  | "hostMap"
  | "hostWorkspaceName"
  | "mainView"
  | "selectedTaskJobId"
  | "openHostTasks"
  | "q"
> }) {
  const { t } = useI18n();
  const openApproval = useNavigationStore(s => s.openApproval);
  const {
    activityGroups,
    hostMap,
    hostWorkspaceName,
    mainView,
    selectedTaskJobId,
    openHostTasks,
    q,
  } = model;
  return (
    <>
      {activityGroups.map(({ bucket, items }) => (
        <div key={bucket}>
          <div className="time-group-head">{dateBucketLabel(bucket)}</div>
          {items.map((j) => {
            const h = hostMap.get(j.host_id);
            const tag = hostWorkspaceName.get(j.host_id) ?? h?.name ?? "";
            const isActive =
              mainView === "history" && selectedTaskJobId === j.job_id;
            return (
              <ButtonBase
                key={j.job_id}
                className={`feed-item ${isActive ? "active" : ""}`}
                onClick={() => {
                  if (j.state === "pending_approval") {
                    openApproval("job:" + j.job_id);
                  } else {
                    openHostTasks(j.host_id, j.job_id);
                  }
                }}
              >
                <div className="feed-top">
                  <span className="feed-title">{jobName(j)}</span>
                  <span className="feed-right">
                    {tag && <span className="feed-tag">{tag}</span>}
                    <span className={`sdot ${jobStatusTone(j)}`} />
                  </span>
                </div>
                <div className="feed-sub">
                  {h ? `${h.name} · ` : ""}
                  {jobFeedSummary(j)}
                </div>
              </ButtonBase>
            );
          })}
        </div>
      ))}
      {activityGroups.length === 0 && (
        <div className="sb-empty">
          {q ? t("没有匹配的动态记录", "No matching activity") : t("暂无最近任务动态", "No recent job activity")}
        </div>
      )}
    </>
  );
}
