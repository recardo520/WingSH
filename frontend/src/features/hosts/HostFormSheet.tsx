import { desktopCall, errorText } from "../../api";
import { translateBackendText, useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { Modal } from "../../shared/ui/Modal";
import { HostConnectionTestButton, HostConnectionTestTray } from "./HostConnectionTestPanel";

import { useHostForm, type HostFormProps } from "./useHostForm";
import { HostConnectionFields } from "./HostConnectionFields";
import { ProxyFields } from "./ProxyFields";
import { HostAuthenticationFields } from "./HostAuthenticationFields";
import { HostPermissionFields } from "./HostPermissionFields";
import { HostAdvancedFields } from "./HostAdvancedFields";

export function HostFormSheet(props: HostFormProps) {
 const { t, locale } = useI18n();
 const model = useHostForm(props);
 const {
    quickPasteOpen,
    setQuickPasteOpen,
    quickPaste,
    setQuickPaste,
    quickPasteNote,
    setQuickPasteNote,
    quickPasteInputRef,
    cancelTestRef,
    error,
    setError,
    errorRef,
    busy,
    setBusy,
    setDirty,
    confirmDiscard,
    setConfirmDiscard,
    deleting,
    setDeleting,
    secretBusy,
    production,
    authMethod,
    privateKeyBusy,
    agentFingerprint,
    rememberSecret,
    khBusy,
    picking,
    requestClose,
    needsSecretField,
    buildHostInput,
    testDisabled,
    connectionTest,
    applyQuickPaste,
    modalTitle,
    initial,
    hosts,
    close,
    save,
    onDeleted,
  } = model;
  return (
    <Modal
      title={modalTitle}
      titleBadge={
        production ? <span className="host-prod-badge">{t("生产", "Prod")}</span> : undefined
      }
      headerActions={
        !initial ? (
          <button
            type="button"
            className={`host-head-pill ${quickPasteOpen ? "active" : ""}`}
            aria-expanded={quickPasteOpen}
            disabled={busy}
            title={t(
              "粘贴 ssh 命令自动填充地址、端口、用户和私钥路径",
              "Paste an ssh command to auto-fill address, port, user, and private key path",
            )}
            onClick={() => setQuickPasteOpen((open) => !open)}
          >
            <Icon name="terminal" className="sm" />
            <span>{t("从 SSH 命令解析", "Parse SSH command")}</span>
          </button>
        ) : undefined
      }
      close={requestClose}
      busy={busy || khBusy || secretBusy || privateKeyBusy || Boolean(picking)}
      size="md"
      className="host-form-sheet"
    >
      <form
        onInput={(e) => {
          if ((e.target as HTMLElement | null)?.closest("[data-ignore-dirty]")) {
            return;
          }
          setDirty(true);
          setConfirmDiscard(false);
        }}
        onChange={(e) => {
          if ((e.target as HTMLElement | null)?.closest("[data-ignore-dirty]")) {
            return;
          }
          setDirty(true);
          setConfirmDiscard(false);
        }}
        onSubmit={async (e) => {
          e.preventDefault();
          if (model.connectionMode === "proxy" && model.proxy.loading) return;
          setBusy(true);
          setError("");
          setConfirmDiscard(false);
          try {
            if (authMethod === "agent" && !agentFingerprint.trim()) {
              throw new Error(
                t(
                  "请读取并选择用于此主机的 Agent 公钥，或填写公钥指纹。",
                  "Load and select an SSH Agent public key for this host, or enter its fingerprint.",
                ),
              );
            }
            if (cancelTestRef.current) {
              await cancelTestRef.current();
            }
            await save(
              buildHostInput(),
              needsSecretField && rememberSecret,
            );
            setDirty(false);
          } catch (err) {
            setError(errorText(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        {!initial && quickPasteOpen && (
          <div className="host-quick-paste-bar" data-ignore-dirty="true">
            <div className="input-with-btn">
              <input
                ref={quickPasteInputRef}
                aria-label={t("粘贴 SSH 命令", "Paste SSH command")}
                className="native-input"
                value={quickPaste}
                onChange={(e) => {
                  setQuickPaste(e.target.value);
                  setQuickPasteNote("");
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    applyQuickPaste();
                  }
                }}
                placeholder={t(
                  "粘贴如：ssh root@192.168.1.10 -p 2222 -i ~/.ssh/id_ed25519",
                  "Paste e.g. ssh root@192.168.1.10 -p 2222 -i ~/.ssh/id_ed25519",
                )}
              />
              <button
                type="button"
                className="btn primary"
                disabled={busy || !quickPaste.trim()}
                onClick={applyQuickPaste}
              >
                {t("解析填充", "Parse & Fill")}
              </button>
            </div>
            {quickPasteNote && <p className="footnote">{quickPasteNote}</p>}
          </div>
        )}

        <div className="dialog-body">
          {/* Section 1: Connection & target */}
          <HostConnectionFields model={model} />

          {/* Section 2: Authentication */}
          <HostAuthenticationFields model={model} />
          {model.connectionMode === "proxy" && (
            <section className="host-section">
              <ProxyFields proxy={model.proxy} busy={busy} />
            </section>
          )}

          {/* Section 3: AI permissions & safety */}
          <HostPermissionFields model={model} />

          {/* Section 4: Workspace & advanced options */}
          <HostAdvancedFields model={model} />

          {error && (
            <div ref={errorRef} className="msg-error host-compact-msg" role="alert">
              {translateBackendText(error, locale)}
            </div>
          )}
        </div>

        <HostConnectionTestTray test={connectionTest} hosts={hosts} />

        {confirmDiscard && (
          <div className="dialog-pinned-notice" role="alert">
            <span>
              {t(
                "有未保存的主机配置更改，确定放弃并关闭？",
                "You have unsaved host configuration changes. Discard and close?",
              )}
            </span>
            <div className="inline-actions">
              <button
                type="button"
                className="btn sm"
                onClick={() => setConfirmDiscard(false)}
              >
                {t("继续编辑", "Keep editing")}
              </button>
              <button type="button" className="btn sm danger" onClick={close}>
                {t("放弃更改", "Discard changes")}
              </button>
            </div>
          </div>
        )}

        {deleting && (
          <div className="dialog-pinned-notice" role="alert">
            <span>
              {t(
                "确认删除「{name}」？将清除该主机已记住及本次运行使用的凭据，保留历史任务与审计。活动连接、终端、进行中或待审批的任务以及跳板引用会阻止删除。",
                "Delete \"{name}\"? Saved and session credentials for this host will be cleared, while task history and audit logs are preserved. Active connections, terminals, running/pending tasks, or jump host references will prevent deletion.",
                { name: initial?.name ?? "" },
              )}
            </span>
          </div>
        )}

        <div className="dialog-foot">
          <div className="dialog-foot-left">
            {initial && onDeleted && (
              <>
                <button
                  type="button"
                  className="btn danger"
                  disabled={busy || khBusy || secretBusy || Boolean(picking)}
                  onClick={async () => {
                    if (!deleting) {
                      setConfirmDiscard(false);
                      setDeleting(true);
                      return;
                    }
                    setBusy(true);
                    setError("");
                    try {
                      await desktopCall("DeleteHost", initial.id);
                      await onDeleted();
                    } catch (err) {
                      setError(errorText(err));
                    } finally {
                      setBusy(false);
                    }
                  }}
                >
                  {deleting ? t("确认删除主机", "Confirm Delete") : t("删除主机", "Delete Host")}
                </button>
                {deleting && (
                  <button
                    type="button"
                    className="btn"
                    disabled={busy}
                    onClick={() => setDeleting(false)}
                  >
                    {t("取消删除", "Cancel")}
                  </button>
                )}
              </>
            )}
            {!deleting && (
              <HostConnectionTestButton
                test={connectionTest}
                disabled={testDisabled}
              />
            )}
          </div>
          <button
            type="button"
            className="btn"
            disabled={busy}
            onClick={requestClose}
          >
            {t("取消", "Cancel")}
          </button>
          <button type="submit" className="btn primary" disabled={busy || (model.connectionMode === "proxy" && model.proxy.loading)}>
            {busy ? t("保存中…", "Saving…") : t("保存主机", "Save Host")}
          </button>
        </div>
      </form>
    </Modal>
  );
}
