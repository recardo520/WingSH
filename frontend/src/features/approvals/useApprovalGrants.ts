import { useMemo } from "react";
import { desktopCall } from "../../api";
import { useCoreActions, useCoreDataStore, useFeedbackStore } from "../../app/state/coreStore";
import { message } from "../../shared/i18n";

export function useApprovalGrants() {
  const { action } = useCoreActions();
  const busyKeys = useFeedbackStore((s) => s.busyKeys);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const approvalGrants = useCoreDataStore((s) => s.snapshot?.approval_grants);
  const grants = useMemo(
    () =>
      [...(approvalGrants ?? [])].sort(
        (a, b) => Date.parse(a.expires_at) - Date.parse(b.expires_at),
      ),
    [approvalGrants],
  );

  function revokeGrant(id: string) {
    return action("grant:" + id, async () => {
      await desktopCall("RevokeApprovalGrant", id);
      pushToast(message("已撤销「{host}」临时免确认", 'Revoked temporary grant for "{host}"', {
        host: hostMap.get(id)?.name ?? id,
      }), "warn");
    });
  }

  function revokeAll() {
    return action("grant:all", async () => {
      for (const grant of grants) {
        await desktopCall("RevokeApprovalGrant", grant.host_id);
      }
      pushToast(message("已撤销全部 {n} 台主机临时免确认", "Revoked temporary grants for all {n} hosts", {
        n: grants.length,
      }), "warn");
    });
  }

  return { grants, isBusy: (key: string) => busyKeys.has(key), revokeGrant, revokeAll };
}
