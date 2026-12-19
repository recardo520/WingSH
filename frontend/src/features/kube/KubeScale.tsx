import { Modal } from "../../shared/ui/Modal";
import { useState } from "react";
import { desktopCall, errorText } from "../../api";
import type {
  protocol_KubeBinding as Binding,
  protocol_KubeResource as Resource,
  protocol_KubeScale as Receipt,
} from "../../api/desktopContract";
import type { Failure } from "../../api/types/common";
import { useI18n } from "../../shared/i18n";

export function ScaleStatus({ state, receipt }: { state: string; receipt?: Receipt }) {
  const { t } = useI18n();
  switch (state) {
    case "written": {
      const verified = receipt?.converged && (!receipt.readback || receipt.readback === "ready");
      const message = verified
        ? receipt.desired === 0
          ? t("已缩容至零", "Scaled down to zero")
          : t("已就绪", "Ready")
        : receipt?.readback === "failed"
          ? t("回读失败，请重新查询", "Readback failed. Refresh the resource.")
          : receipt?.readback === "replaced"
            ? t("原资源已被替换，请核对目标", "Resource replaced. Verify the target.")
            : receipt?.readback === "desired_changed"
              ? t("期望副本数已再次变化，请重新查询", "Desired count changed again. Refresh the resource.")
              : receipt?.readback === "progressing"
                ? t("等待副本达到目标", "Waiting for replicas")
                : t("尚未确认就绪", "Readiness unconfirmed");
      return (
        <>
          {t("已写入", "Written")} · {message}
          {receipt?.ready != null && " · " + receipt.ready + "/" + receipt.desired}
        </>
      );
    }
    case "pending":
      return t("正在处理，请勿重复提交。", "In progress. Do not resubmit.");
    case "unknown":
      return t("写入结果待核实，请勿重复提交。", "Outcome unconfirmed. Do not resubmit.");
    case "conflict":
      return t("资源已变化，请重新查询并确认。", "Resource changed. Refresh and review again.");
    case "rejected":
      return t("审批已拒绝。", "Approval rejected.");
    case "denied":
      return t("集群拒绝了写入。", "The cluster denied the write.");
    case "preflight_failed":
      return t("预检失败，未写入。", "Preflight failed. No write sent.");
    case "interrupted":
      return t("操作在写入前中断。", "Interrupted before dispatch.");
    case "stopped":
      return t("操作已停止，未写入。", "Stopped before dispatch.");
    case "failed":
      return t("写入失败。", "Write failed.");
    default:
      return t("无法识别回执，请核实后再操作。", "Unrecognized receipt. Verify before proceeding.");
  }
}

export function KubeScale({
  binding,
  namespace,
  item,
  close,
  complete,
}: {
  close: () => void;
  complete: (receipt: Receipt) => void;
  binding: Binding;
  namespace: string;
  item: Resource;
}) {
  const { t } = useI18n();
  const [value, setValue] = useState(String(item.desired));

  const [key] = useState(() => crypto.randomUUID());
  const [validated, setValidated] = useState(false);

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ message: string; state?: string; id?: string }>();
  const n = Number(value);
  const valid = /^\d+$/.test(value) && n <= 2147483647 && n !== item.desired;

  async function submit() {
    if (!valid || !item.revision || busy) return;
    const request = {
      key,
      workspace_id: binding.workspace_id,
      cluster_id: binding.id,
      namespace,
      deployment: item.name,
      replicas: n,
    };
    setBusy(true);
    try {
      if (!validated) {
        await desktopCall("PreviewKubeScale", request, item.revision);
        setValidated(true);
      } else {
        complete(await desktopCall("ScaleKube", request, item.revision));
      }
    } catch (e) {
      const details = (e as Failure)?.details;
      setError({
        message: errorText(e),
        state: typeof details?.scale_state === "string" ? details.scale_state : undefined,
        id: typeof details?.receipt_id === "string" ? details.receipt_id : undefined,
      });
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={t("调整 Deployment 副本数", "Scale Deployment")} busy={busy} close={close}>
      <div className="dialog-body kube-stack">
        <span className="footnote">
          {binding.context} / {namespace}
        </span>
        <strong>{item.name}</strong>
        {error ? (
          <p className="msg-error" role="alert">
            {error.state ? (
              <ScaleStatus state={error.state} />
            ) : !validated ? (
              t("预检未通过，未写入。", "Preflight did not pass. No write sent.")
            ) : (
              t("请重新查询状态，不要直接重试。", "Check the current state before any new request.")
            )}{" "}
            {error.message}
            {validated && (
              <>
                {" "}
                · <code>{error.id ?? key}</code>
              </>
            )}
          </p>
        ) : (
          <>
            <label>
              {t("目标副本数", "Target replicas")}
              <input
                className="native-input"
                type="number"
                min={0}
                max={2147483647}
                step={1}
                value={value}
                disabled={busy}
                onChange={(e) => {
                  setValue(e.target.value);
                  setValidated(false);
                }}
              />
            </label>
            <strong className="kube-delta">
              {item.desired} → {valid ? n : "—"}{" "}
              {valid && " (" + (n > item.desired ? "+" : "") + (n - item.desired) + ")"}
            </strong>
            {valid && n === 0 && (
              <p className="msg-error">
                {t("缩容至零将停止所有副本。", "Scaling to zero stops all replicas.")}
              </p>
            )}
            {validated && (
              <span role="status">{t("预检通过，尚未写入", "Preflight passed. Not yet written.")}</span>
            )}
          </>
        )}
      </div>
      <div className="dialog-foot">
        <button className="btn" disabled={busy} onClick={close}>
          {error ? t("关闭", "Close") : t("取消", "Cancel")}
        </button>
        {!error && (
          <button
            className={validated && n === 0 ? "btn danger" : "btn primary"}
            disabled={busy || !valid}
            onClick={() => void submit()}
          >
            {!validated
              ? t("预检", "Preflight")
              : n === 0
                ? t("确认停止全部副本", "Stop all replicas")
                : t("确认变更", "Confirm scaling")}
          </button>
        )}
      </div>
    </Modal>
  );
}
