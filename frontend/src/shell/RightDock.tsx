import { EnvironmentList, RiskList, ScriptCode } from "../features/jobs/ScriptCode";
import { useNavigationStore } from "../app/state/tabsStore";
import { ApprovalDock } from "./ApprovalDock";
import { SessionInspector } from "./InspectorDock";
import { useI18n } from "../shared/i18n";

export { EnvironmentList, RiskList, ScriptCode };

export function RightDock() {
  const { t } = useI18n();
  const dockMode = useNavigationStore((s) => s.dockMode);

  const paneClass =
    dockMode === "inspector"
      ? "dock-pane open-inspector"
      : dockMode === "approvals"
        ? "dock-pane open-approvals"
        : "dock-pane";

  return (
    <aside
      className={paneClass}
      aria-label={
        dockMode === "approvals"
          ? t("AI 审批抽屉", "AI approvals drawer")
          : t("主机与会话检查器", "Host & session inspector")
      }
      aria-hidden={!dockMode}
    >
      {dockMode === "approvals" ? (
        <ApprovalDock />
      ) : dockMode === "inspector" ? (
        <SessionInspector />
      ) : null}
    </aside>
  );
}
