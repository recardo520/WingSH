import { useEffect, useState } from "react";
import { desktopCall, errorText, type OutputLogPolicy } from "../../api";
import { useDirtyGuard } from "../../app/state/stores/dirtyGuardStore";
import { useI18n, message, useMessageState } from "../../shared/i18n";

const MIB = 1048576;

type PolicyDraft = {
  retentionDays: string;
  maxMiB: string;
  maxRecordMiB: string;
};

function toDraft(policy: OutputLogPolicy): PolicyDraft {
  return {
    retentionDays: String(policy.retention_days),
    maxMiB: String(Math.round(policy.max_bytes / MIB)),
    maxRecordMiB: String(Math.round(policy.max_record_bytes / MIB)),
  };
}

let sharedPolicy: OutputLogPolicy | null = null;
const policyListeners = new Set<(policy: OutputLogPolicy) => void>();

function publishSharedPolicy(policy: OutputLogPolicy) {
  sharedPolicy = policy;
  for (const listener of policyListeners) {
    listener(policy);
  }
}

export function OutputLogSettings() {
  const { t } = useI18n();
  const [policy, setPolicy] = useState<OutputLogPolicy | null>(sharedPolicy);
  const [draft, setDraft] = useState<PolicyDraft>(() =>
    sharedPolicy
      ? toDraft(sharedPolicy)
      : { retentionDays: "", maxMiB: "", maxRecordMiB: "" },
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useMessageState();
  const [saved, setSaved] = useState(false);
  const original = policy && toDraft(policy);
  useDirtyGuard("log-retention", "settings", {
    dirty: !!original && (
      draft.retentionDays !== original.retentionDays ||
      draft.maxMiB !== original.maxMiB ||
      draft.maxRecordMiB !== original.maxRecordMiB
    ),
    busy: busy && !!policy,
  });

  useEffect(() => {
    const onSync = (next: OutputLogPolicy) => {
      setPolicy(next);
      setDraft(toDraft(next));
      setSaved(false);
      setError("");
    };
    policyListeners.add(onSync);
    return () => {
      policyListeners.delete(onSync);
    };
  }, []);

  async function load() {
    setBusy(true);
    setError("");
    try {
      const next = await desktopCall("OutputLogPolicy");
      setPolicy(next);
      setDraft(toDraft(next));
      sharedPolicy = next;
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    if (!policy && !busy) {
      void load();
    }
  }, []);

  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (!policy || busy) return;
    const days = Number(draft.retentionDays.trim());
    const maxMiB = Number(draft.maxMiB.trim());
    const maxRecordMiB = Number(draft.maxRecordMiB.trim());

    if (!Number.isInteger(days) || days < 1 || days > 3650) {
      setError(message("保留天数需为 1–3650 之间的整数。", "Retention days must be an integer between 1 and 3650."));
      return;
    }
    if (!Number.isInteger(maxMiB) || maxMiB < 16 || maxMiB > 65536) {
      setError(message("总容量需为 16–65536 MiB 之间的整数。", "Total capacity must be an integer between 16 and 65536 MiB."));
      return;
    }
    if (!Number.isInteger(maxRecordMiB) || maxRecordMiB < 1 || maxRecordMiB > maxMiB) {
      setError(message("单条记录上限需为 1–{maxMiB} MiB 之间的整数。", "Per-record limit must be an integer between 1 and {maxMiB} MiB.", { maxMiB }));
      return;
    }

    const next: OutputLogPolicy = {
      retention_days: days,
      max_bytes: maxMiB * MIB,
      max_record_bytes: maxRecordMiB * MIB,
    };

    setBusy(true);
    setError("");
    setSaved(false);
    try {
      await desktopCall("SaveOutputLogPolicy", next);
      publishSharedPolicy(next);
      setSaved(true);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  const parsedMaxMiB = Number(draft.maxMiB.trim());
  const recordMaxAttr =
    Number.isFinite(parsedMaxMiB) && parsedMaxMiB >= 1 ? parsedMaxMiB : 65536;

  return (
    <div className="inset-group">
      <div className="inset-block output-log-settings-panel">
        <div className="output-log-settings-title">{t("输出与终端日志保留", "Output & terminal log retention")}</div>
        <p className="footnote output-log-settings-desc">
          {t(
            "到期或超过容量时清理最早结束的任务输出和终端记录，保留历史摘要。降低上限可能立即清理历史输出。",
            "When logs expire or exceed capacity, the oldest finished job outputs and terminal recordings are pruned while keeping history summaries. Lowering limits may prune older outputs immediately.",
          )}
        </p>
        {error && (
          <div className="global-alert error" role="alert">
            <span className="global-alert-text">{error}</span>
          </div>
        )}
        {!policy ? (
          <div className="inline-actions">
            <button
              type="button"
              className="btn sm"
              disabled={busy}
              onClick={() => void load()}
            >
              {busy ? t("正在读取…", "Loading…") : t("重试读取", "Retry")}
            </button>
          </div>
        ) : (
          <form onSubmit={(e) => void save(e)}>
            <fieldset disabled={busy}>
              <label>
                <span>{t("保留天数", "Retention (days)")}</span>
                <input
                  className="native-input"
                  type="number"
                  required
                  min={1}
                  max={3650}
                  step={1}
                  value={draft.retentionDays}
                  onChange={(e) => {
                    setSaved(false);
                    setError("");
                    setDraft((cur) => ({ ...cur, retentionDays: e.target.value }));
                  }}
                />
              </label>
              <label>
                <span>{t("总容量（MiB）", "Total storage (MiB)")}</span>
                <input
                  className="native-input"
                  type="number"
                  required
                  min={16}
                  max={65536}
                  step={1}
                  value={draft.maxMiB}
                  onChange={(e) => {
                    setSaved(false);
                    setError("");
                    setDraft((cur) => ({ ...cur, maxMiB: e.target.value }));
                  }}
                />
              </label>
              <label>
                <span>{t("单条记录上限（未压缩 MiB）", "Max per record (uncompressed MiB)")}</span>
                <input
                  className="native-input"
                  type="number"
                  required
                  min={1}
                  max={recordMaxAttr}
                  step={1}
                  value={draft.maxRecordMiB}
                  onChange={(e) => {
                    setSaved(false);
                    setError("");
                    setDraft((cur) => ({ ...cur, maxRecordMiB: e.target.value }));
                  }}
                />
              </label>
              <button className="btn sm primary" type="submit">
                {busy ? t("正在保存…", "Saving…") : t("保存保留设置", "Save retention settings")}
              </button>
            </fieldset>
          </form>
        )}
        {saved && (
          <p className="msg-success output-log-settings-saved" role="status">
            {t("日志保留设置已保存。", "Log retention settings saved.")}
          </p>
        )}
      </div>
    </div>
  );
}
