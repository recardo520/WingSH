import { type Host } from "../api";
import { EnvironmentList, RiskList, ScriptCode } from "../features/jobs/ScriptCode";
import { useOverlayStore } from "../app/state/stores/overlayStore";
import { useNavigationStore } from "../app/state/tabsStore";
import { ApprovalDock } from "./ApprovalDock";
import { SessionInspector } from "./InspectorDock";
import { useI18n } from "../shared/i18n";

export { EnvironmentList, RiskList, ScriptCode };

export function RightDock({
  preferredApprovalJobId,
  onEditHost,
  onAddViaJump,
}: {
  preferredApprovalJobId?: string;
  onEditHost: (host: Host) => void;
  onAddViaJump: (jumpHost: Host) => void;
}) {
  const { t } = useI18n();
  const storePreferredJobId = useOverlayStore((s) => s.preferredApprovalJobId);
  const effectivePreferredJobId = preferredApprovalJobId ?? storePreferredJobId;
  const dockMode = useNavigationStore((s) => s.dockMode);
  const approvalsWide = useNavigationStore((s) => s.approvalsWide);

  const paneClass =
    dockMode === "inspector"
      ? "dock-pane open-inspector"
      : dockMode === "approvals"
        ? `dock-pane open-approvals ${approvalsWide ? "wide" : ""}`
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
        <ApprovalDock preferredJobId={effectivePreferredJobId} />
      ) : dockMode === "inspector" ? (
        <SessionInspector
          onEditHost={onEditHost}
          onAddViaJump={onAddViaJump}
        />
      ) : null}
    </aside>
  );
}
