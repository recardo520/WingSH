import { useState } from "react";
import { errorText } from "../../api";
import { useCoreActions, useFeedbackStore } from "../../app/state/coreStore";
import { recordApproval, type ApprovalSummary, type Outcome } from "../../app/state/stores/approvalHistory";
import { message, translateBackendText, useI18n } from "../../shared/i18n";

export type DecisionState = ReturnType<typeof useDecision>;

export function useDecision(summary: ApprovalSummary) {
  const { locale } = useI18n();
  const { refresh } = useCoreActions();
  const busy = useFeedbackStore((s) => s.busyKeys.has(summary.key));
  const [pending, setPending] = useState<Outcome | null>(null);
  const [error, setError] = useState("");

  async function decide(
    outcome: Outcome,
    send: () => Promise<unknown>,
    clear?: () => void,
    project?: string,
  ) {
    const feedback = useFeedbackStore.getState();
    if (feedback.busyKeys.has(summary.key)) return;
    feedback.addBusy(summary.key);
    setPending(outcome);
    setError("");
    try {
      await send();
      // Commit before refresh. Never retain an input or repeat a successful write.
      clear?.();
      recordApproval(project ? { ...summary, project } : summary, outcome);
      if (!(await refresh())) {
        feedback.setError(
          message("申请已处理，但列表刷新失败。请刷新状态。", "Decision saved. Refresh to reload the queue."),
        );
      }
    } catch (e) {
      setError(errorText(e));
    } finally {
      setPending(null);
      feedback.removeBusy(summary.key);
    }
  }
  return { decide, busy, pending, error: translateBackendText(error, locale) };
}
