import { useCallback, useEffect, useRef, useState } from "react";
import { desktopCall, errorText, type PrivacyDashboard, type Snapshot } from "../../api";
import { adaptPrivacyDashboard } from "../../api/adapters";
import { useAirlockStore } from "./airlockStore";

export function usePrivacyStatus(open: boolean, privacySummary: Snapshot["privacy"]) {
  const advanceAirlockCursor = useAirlockStore((s) => s.advanceAirlockCursor);
  const [privacyDash, setPrivacyDash] = useState<PrivacyDashboard | null>(null);
  const [privacyLoading, setPrivacyLoading] = useState(false);
  const [privacyErr, setPrivacyErr] = useState("");
  const privacyReqRef = useRef(0);
  const privacyAcceptedRef = useRef({ processId: "", generation: 0 });

  const loadPrivacyPopover = useCallback(async () => {
    const seq = ++privacyReqRef.current;
    setPrivacyLoading(true);
    setPrivacyErr("");
    try {
      const res = adaptPrivacyDashboard(await desktopCall("PrivacyStats", "session"));
      if (seq !== privacyReqRef.current) return;
      const cur = privacyAcceptedRef.current;
      if (
        cur.processId === res.process_id &&
        res.stats_generation < cur.generation
      ) {
        return;
      }
      privacyAcceptedRef.current = {
        processId: res.process_id,
        generation: res.stats_generation,
      };
      setPrivacyDash(res);
      if (res.process_id && res.live_latest_seq > 0) {
        advanceAirlockCursor(
          res.process_id,
          res.stats_generation,
          res.live_latest_seq,
        );
      }
    } catch (e) {
      if (seq === privacyReqRef.current) setPrivacyErr(errorText(e));
    } finally {
      if (seq === privacyReqRef.current) setPrivacyLoading(false);
    }
  }, [advanceAirlockCursor]);

  useEffect(() => {
    if (!open) return;
    void loadPrivacyPopover();
  }, [
    open,
    privacySummary?.event_seq,
    privacySummary?.stats_generation,
    privacySummary?.process_id,
    privacySummary?.revision,
    loadPrivacyPopover,
  ]);

  return { privacyDash, privacyLoading, privacyErr, loadPrivacyPopover };
}
