import { useEffect, useRef, useState } from "react";
import { desktopCall, errorText, stateLabel, terminal, type Job } from "../../api";
import { UnifiedDiffView } from "../files/FileDiff";
import { Icon } from "../../shared/ui/Icon";
import { Modal } from "../../shared/ui/Modal";
import { backendMessage, useI18n, message, useMessageState } from "../../shared/i18n";
import { useCoreActions } from "../../app/state/coreStore";
import { useDirtyGuard } from "../../app/state/stores/dirtyGuardStore";

export function SFTPSafeEditModal({
  hostID,
  connectionID,
  remotePath,
  onClose,
  onSaved,
}: {
  hostID: string;
  connectionID: string;
  remotePath: string;
  onClose: () => void;
  onSaved?: () => void;
}) {
  const { t } = useI18n();
  const { refresh } = useCoreActions();
  const [loading, setLoading] = useState(true);
  const [text, setText] = useState("");
  const [original, setOriginal] = useState("");
  const [hash, setHash] = useState("");
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<Job | null>(null);
  const [error, setError] = useMessageState();
  const [notice, setNotice] = useMessageState();
  const [confirmDiscard, setConfirmDiscard] = useState(false);
  const [checkVersion, setCheckVersion] = useState(0);
  const submission = useRef<{ signature: string; key: string } | null>(null);

  const dirty = !loading && text !== original;
  const isBusy = loading || busy || Boolean(pending);

  const discardDraft = () => {
    setText(original);
    setConfirmDiscard(false);
  };

  useDirtyGuard(`sftp-safe-edit:${hostID}`, `session:${hostID}`, {
    dirty,
    busy: isBusy,
    discard: discardDraft,
  });
  useDirtyGuard(`sftp-safe-edit:${hostID}`, `session-files:${hostID}`, {
    dirty,
    busy: isBusy,
    discard: discardDraft,
  });

  const loadRemote = async () => {
    setLoading(true);
    setError("");
    setNotice("");
    try {
      const page = await desktopCall("FileRead", {
        connection_id: connectionID,
        path: remotePath,
      });
      setText(page.text ?? "");
      setOriginal(page.text ?? "");
      setHash(page.sha256 ?? "");
      submission.current = null;
    } catch (err) {
      setError(errorText(err));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadRemote();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connectionID, remotePath]);

  useEffect(() => {
    if (!pending) return;
    let alive = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const job = await desktopCall("Job", pending.job_id);
        if (!alive) return;
        if (!terminal(job.state)) {
          timer = setTimeout(() => void poll(), 600);
          return;
        }
        if (job.state !== "succeeded") {
          if (job.state !== "unknown") submission.current = null;
          setPending(null);
          setNotice("");
          setError(
            job.error?.message
              ? job.error.message
              : message(
                  "安全保存{state}，原草稿已保留。",
                  "Safe save {state}; your draft was preserved.",
                  { state: message(stateLabel(job.state, "zh-CN"), stateLabel(job.state, "en")) },
                ),
          );
          return;
        }
        const page = await desktopCall("FileRead", {
          connection_id: connectionID,
          path: remotePath,
        });
        if (!alive) return;
        setText(page.text ?? "");
        setOriginal(page.text ?? "");
        setHash(page.sha256 ?? "");
        setPending(null);
        submission.current = null;
        setError("");
        setNotice(
          message(
            "已保存到服务器，并自动留存本地加密备份。",
            "Saved to server with an encrypted local backup.",
          ),
        );
        await refresh();
        onSaved?.();
      } catch (err) {
        if (alive) {
          setError(
            message(
              "文件变更已提交，读取结果失败，请点击「重新检查结果」：{error}",
              'Changes submitted, but reading the result failed. Click "Recheck result": {error}',
              { error: backendMessage(errorText(err)) },
            ),
          );
        }
      }
    };
    void poll();
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [pending?.job_id, checkVersion, connectionID, remotePath, refresh, onSaved]);

  const handleSave = async () => {
    if (isBusy || !dirty || !connectionID) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const params = { path: remotePath, text, expected_sha256: hash };
      const signature = JSON.stringify([connectionID, params]);
      if (submission.current?.signature !== signature) {
        submission.current = { signature, key: crypto.randomUUID() };
      }
      const job = await desktopCall("FileCreate", {
        connection_id: connectionID,
        idempotency_key: submission.current.key,
        ...params,
      });
      setPending(job);
      setNotice(
        message("文件变更已提交，正在保存到服务器…", "Changes submitted, saving to server…"),
      );
      await refresh();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  const requestClose = () => {
    if (isBusy) return;
    if (dirty) {
      setConfirmDiscard(true);
      return;
    }
    onClose();
  };

  return (
    <Modal
      title={t("安全编辑", "Safe edit")}
      size="lg"
      busy={isBusy}
      close={requestClose}
    >
      <div className="dialog-body sftp-safe-edit-body">
        <div className="sftp-safe-edit-path mono" title={remotePath}>
          <Icon name="shield" className="sm" />
          <span>{remotePath}</span>
        </div>

        <p className="footnote" role="status">
          {t(
            "保存前会自动校验远端文件是否有改动，并留存本地加密备份（需远端已安装 Python 3）。",
            "Verifies remote hash before saving and stores an encrypted local backup (requires Python 3 on the remote host).",
          )}
        </p>

        {loading && !error && (
          <p className="muted" role="status">
            {t(
              "正在读取远端文件内容（UTF-8 · 上限 256 KiB）…",
              "Reading remote file (UTF-8 · 256 KiB limit)…",
            )}
          </p>
        )}

        {!loading && hash && (
          <>
            <label className="sftp-field-label">
              <span>{t("文件内容", "File content")}</span>
              <textarea
                aria-label={t("安全编辑文件内容", "Safe edit file content")}
                className="native-input mono sftp-safe-edit-textarea"
                rows={14}
                value={text}
                disabled={isBusy}
                onChange={(e) => {
                  setText(e.target.value);
                  setConfirmDiscard(false);
                }}
              />
            </label>

            {dirty && (
              <div aria-label={t("安全编辑修改对比", "Safe edit diff")}>
                <div className="footnote" style={{ marginBottom: "4px" }}>
                  {t(
                    "修改对比",
                    "Diff preview",
                  )}
                </div>
                <UnifiedDiffView before={original} after={text} compact />
              </div>
            )}
          </>
        )}

        {confirmDiscard && (
          <div className="msg-warn" role="alert">
            <span>
              {t(
                "当前有未保存的修改。确定要放弃草稿并关闭编辑器吗？",
                "You have unsaved changes. Discard draft and close?",
              )}
            </span>
            <div className="inline-actions" style={{ marginTop: "8px" }}>
              <button
                type="button"
                className="btn sm"
                onClick={() => setConfirmDiscard(false)}
              >
                {t("继续编辑", "Keep editing")}
              </button>
              <button
                type="button"
                className="btn sm danger"
                onClick={() => {
                  discardDraft();
                  onClose();
                }}
              >
                {t("放弃草稿并关闭", "Discard & close")}
              </button>
            </div>
          </div>
        )}

        {notice && (
          <p className="msg-notice" role="status">
            {notice}
          </p>
        )}

        {error && (
          <div className="msg-error" role="alert">
            <div>{error}</div>
            {connectionID &&
              /冲突|哈希|变化|CONFLICT|HASH|CHANGED|MISMATCH/i.test(error) && (
                <div className="inline-actions" style={{ marginTop: "6px" }}>
                  <button
                    type="button"
                    className="btn sm"
                    disabled={isBusy}
                    onClick={() => void loadRemote()}
                  >
                    {t(
                      "放弃本地修改并重新读取远端最新版本",
                      "Discard local changes and reload latest remote version",
                    )}
                  </button>
                </div>
              )}
          </div>
        )}
      </div>

      <div className="dialog-foot">
        <div className="dialog-foot-left">
          {pending && (
            <button
              type="button"
              className="btn sm"
              onClick={() => {
                setError("");
                setCheckVersion((v) => v + 1);
              }}
            >
              {t("重新检查结果", "Recheck result")}
            </button>
          )}
          {dirty && !isBusy && (
            <button
              type="button"
              className="btn sm"
              onClick={() => setText(original)}
            >
              {t("还原修改", "Revert changes")}
            </button>
          )}
        </div>
        <div className="inline-actions">
          <button
            type="button"
            className="btn"
            disabled={isBusy}
            onClick={requestClose}
          >
            {t("关闭", "Close")}
          </button>
          <button
            type="button"
            className="btn primary"
            disabled={isBusy || !dirty || !hash}
            onClick={() => void handleSave()}
          >
            {pending ? t("保存中…", "Saving…") : t("安全保存到服务器", "Safe save to server")}
          </button>
        </div>
      </div>
    </Modal>
  );
}
