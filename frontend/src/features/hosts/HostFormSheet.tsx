import { Button, ButtonBase, Input } from "../../shared/ui/Controls";
import { useState } from "react";
import { desktopCall, errorText, labels } from "../../api";
import { translateBackendText, useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { EditorConfirmation, Modal, useEditorConfirmation } from "../../shared/patterns/Modal";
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
 const [showErrors, setShowErrors] = useState(false);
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
    dirty,
    secretBusy,
    production,
    authMethod,
    privateKeyBusy,
    agentFingerprint,
    rememberSecret,
    khBusy,
    picking,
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
  const { confirm, ask, cancel } = useEditorConfirmation<"delete" | "discard">();
  const blocked = busy || khBusy || secretBusy || privateKeyBusy || Boolean(picking);
  const saving = busy && confirm === null;
  const approvedChecks = model.inspectAllow.length;

  function requestClose() {
    if (blocked) return;
    if (confirm) cancel();
    else if (dirty) ask("discard");
    else close();
  }

  async function confirmAction() {
    if (!confirm || blocked) return;
    if (confirm === "discard") return close();
    if (!initial || !onDeleted) return;
    setBusy(true);
    setError("");
    try {
      await desktopCall("DeleteHost", initial.id);
      await onDeleted();
    } catch (err) {
      setError(errorText(err));
    } finally {
      cancel();
      setBusy(false);
    }
  }

  return (
    <Modal
      title={modalTitle}
      titleBadge={
        production ? <span className="host-prod-badge">{t("生产", "Prod")}</span> : undefined
      }
      headerActions={
        !initial ? (
          <ButtonBase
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
          </ButtonBase>
        ) : undefined
      }
      close={requestClose}
      busy={blocked}
      size="md"
      className="host-form-sheet"
    >
      <form
        inert={!!confirm}
        onInvalid={(event) => {
          const input = event.target;
          if (!(input instanceof HTMLInputElement) || !input.hasAttribute("data-inline-validation")) return;
          event.preventDefault();
          setShowErrors(true);
          if (input === event.currentTarget.querySelector("input:invalid, select:invalid, textarea:invalid")) input.focus();
        }}
        onInput={(e) => {
          if ((e.target as HTMLElement | null)?.closest("[data-ignore-dirty]")) {
            return;
          }
          setDirty(true);
        }}
        onChange={(e) => {
          if ((e.target as HTMLElement | null)?.closest("[data-ignore-dirty]")) {
            return;
          }
          setDirty(true);
        }}
        onSubmit={async (e) => {
          e.preventDefault();
          if (confirm || blocked || (model.connectionMode === "proxy" && model.proxy.loading)) return;
          setBusy(true);
          setError("");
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
              <Input
                ref={quickPasteInputRef}
                disabled={busy}
                aria-label={t("粘贴 SSH 命令", "Paste SSH command")}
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
              <Button
                variant="primary"
                disabled={busy || !quickPaste.trim()}
                onClick={applyQuickPaste}
              >
                {t("解析填充", "Parse & Fill")}
              </Button>
            </div>
            {quickPasteNote && <p className="footnote">{quickPasteNote}</p>}
          </div>
        )}

        <div className="dialog-body">
          <fieldset className="host-edit-fields" disabled={busy}>
            {/* Section 1: Connection & target */}
            <HostConnectionFields model={model} showErrors={showErrors} />

            {/* Section 2: Authentication */}
            <HostAuthenticationFields model={model} showErrors={showErrors} />
            {model.connectionMode === "proxy" && (
              <section className="host-section">
                <ProxyFields proxy={model.proxy} busy={busy} />
              </section>
            )}

            {/* Section 3: AI permissions & safety */}
            <HostPermissionFields model={model} />

            {/* Section 4: Workspace & advanced options */}
            <HostAdvancedFields model={model} />
          </fieldset>

          {error && (
            <div ref={errorRef} className="msg-error host-compact-msg" role="alert">
              {translateBackendText(error, locale)}
            </div>
          )}
        </div>

        <HostConnectionTestTray test={connectionTest} hosts={hosts} />

        <ButtonBase
          className="host-policy-summary"
          disabled={blocked}
          onClick={(event) => {
            const policy = event.currentTarget.form?.querySelector<HTMLSelectElement>("#host-policy");
            policy?.focus();
            policy?.scrollIntoView({ block: "center" });
          }}
        >
          <span aria-live="polite" aria-atomic="true">
            {t("AI 权限", "AI permissions")} · {labels[model.policy]}
            {model.policy === "confirm" && t(
              " · {count} 项只读检查自动放行",
              approvedChecks === 1 ? " · 1 read-only check auto-approved" : " · {count} read-only checks auto-approved",
              { count: approvedChecks },
            )}
            {model.policy !== "deny" && (model.allowAIAutoConnect
              ? t(" · 允许自动连接", " · Auto-connect allowed")
              : t(" · 连接前确认", " · Ask before connecting"))}
          </span>
          <span>{t("查看设置", "Review settings")}</span>
        </ButtonBase>
        <div className="dialog-foot">
          <div className="dialog-foot-left">
            {initial && onDeleted && (
              <Button variant="plain-danger" disabled={blocked} onClick={() => ask("delete")}>
                <Icon name="trash" className="sm" />
                {t("删除主机", "Delete Host")}
              </Button>
            )}
            <HostConnectionTestButton test={connectionTest} disabled={testDisabled} />
          </div>
          <Button
            disabled={blocked}
            onClick={requestClose}
          >
            {t("取消", "Cancel")}
          </Button>
          <Button type="submit" variant="primary" loading={saving}
            disabled={blocked || (model.connectionMode === "proxy" && model.proxy.loading)}>
            {saving ? t("保存中…", "Saving…") : t("保存主机", "Save Host")}
          </Button>
        </div>
      </form>
      {confirm && (
        <EditorConfirmation
          title={confirm === "delete" ? t("删除主机？", "Delete host?") : t("放弃未保存的修改？", "Discard unsaved changes?")}
          detail={confirm === "delete"
            ? t("将删除主机「{name}」并清除已记住和本次运行使用的凭据，保留任务历史与审计记录。活动连接、终端、进行中或待审批的任务以及跳板引用会阻止删除。",
                "Deleting “{name}” clears saved and session credentials. Task and audit history are kept. Active connections, terminals, running or pending tasks, and jump host references prevent deletion.",
                { name: initial?.name ?? "" })
            : t("关闭后，未保存的主机配置更改将丢失。", "Closing will discard unsaved changes to this host.")}
          action={confirm === "delete" ? t("确认删除主机", "Confirm Delete") : t("放弃更改", "Discard changes")}
          cancelLabel={confirm === "delete" ? t("取消", "Cancel") : t("继续编辑", "Keep editing")}
          busy={blocked} onCancel={cancel} onConfirm={confirmAction}
        />
      )}
    </Modal>
  );
}
