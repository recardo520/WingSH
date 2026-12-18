import { useLayoutEffect, useRef, useState, type FormEvent } from "react";
import type { core_SecretDecision as Decision, core_SecretSummary as Entry } from "../../api/desktopContract";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { isSecretFile, secretKinds, secretPolicies } from "./secretKinds";
import { Modal } from "../../shared/ui/Modal";

export type SecretEdit =
  | { action: "create"; workspace: string; environment?: string }
  | { action: "replace" | "revoke" | "delete" | "policy"; entry: Entry };

export function SecretEditor({ edit, projectName, busy, error, clearError, close, decide }: {
  edit: SecretEdit;
  projectName: string;
  busy: boolean;
  error: string;
  clearError: () => void;
  close: () => void;
  decide: (decision: Decision) => Promise<void>;
}) {
  const { t } = useI18n();
  const [kind, setKind] = useState("text");
  const [discard, setDiscard] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const lastField = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    if (!discard) lastField.current?.focus();
  }, [discard]);

  const action = edit.action;
  const entry = edit.action === "create" ? undefined : edit.entry;
  const isFile = isSecretFile(entry?.type ?? kind);
  const writesValue = action === "create" || action === "replace";
  const title = {
    policy: t("审批策略", "Approval policy"),
    create: t("新增机密", "New secret"),
    replace: t("替换机密", "Replace secret"),
    revoke: t("撤销授权", "Revoke access"),
    delete: t("删除机密", "Delete secret"),
  }[action];

  function requestClose() {
    if (busy) return;
    if (discard) {
      setDiscard(false);
      return;
    }
    const changed = Array.from(form.current!.querySelectorAll("input")).some(input => input.value !== input.defaultValue);
    if (changed || kind !== "text") setDiscard(true);
    else close();
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || discard) return;
    const data = new FormData(event.currentTarget);
    const key = entry?.key ?? String(data.get("key"));
    const input: Decision = edit.action === "create" ? {
      action, id: edit.workspace, environment: String(data.get("environment")),
      key, type: kind, purpose: String(data.get("purpose")),
    } : { action, id: edit.entry.id, version: edit.entry.version };
    if (action === "policy") input.policy = String(data.get("policy"));
    if (writesValue) {
      if (isFile) input.files = [key];
      else input.values = { [key]: String(data.get("secret")) };
    }
    void decide(input);
  }

  return <Modal title={title} className="secret-editor" busy={busy} close={requestClose}>
    <form ref={form} onChange={error ? clearError : undefined} onSubmit={submit} autoComplete="off">
      <div className="dialog-body" inert={discard} onFocusCapture={e => { lastField.current = e.target; }}>
        <div className="secret-context">
          <Icon name="folder" />
          <span>{projectName}{entry && " / " + entry.environment}</span>
        </div>
        {edit.action === "create" ? <>
          <div className="secret-pair">
            <label className="field">
              <span className="field-label">{t("环境名", "Environment")}</span>
              <input name="environment" required disabled={busy} defaultValue={edit.environment} placeholder="production"
                pattern="[A-Za-z0-9][A-Za-z0-9_\-]{0,47}" spellCheck={false} />
            </label>
            <label className="field">
              <span className="field-label">{t("类型", "Type")}</span>
              <select value={kind} disabled={busy} onChange={e => setKind(e.target.value)}>
                {Object.entries(secretKinds(t)).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
              </select>
            </label>
          </div>
          <label className="field">
            <span className="field-label">{t("键名", "Key name")}</span>
            <input className="mono" name="key" required disabled={busy} spellCheck={false}
              pattern="[A-Z][A-Z0-9_]{0,63}" placeholder="PAY_PRIVATE_KEY"
              title={t("以大写字母开头，只能包含大写字母、数字和下划线，最多 64 个字符。", "Start with an uppercase letter. Use up to 64 uppercase letters, digits or underscores.")} />
          </label>
          <label className="field">
            <span className="field-label">{t("用途", "Purpose")}</span>
            <input name="purpose" required disabled={busy} placeholder={t("例如，支付服务签名。请勿填写机密值", "e.g. Payment signing. Do not include the secret.")} />
          </label>
        </> : <div className="secret-target">
          <strong className="mono">{edit.entry.key}</strong>
          <span>{edit.entry.purpose}</span>
        </div>}
        {action === "policy" && <label className="field">
          <span className="field-label">{t("AI 使用策略", "AI usage policy")}</span>
          <select name="policy" defaultValue={entry?.policy || "follow"} disabled={busy}>
            {Object.entries(secretPolicies(t)).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
        </label>}
        {writesValue && <label className="field" hidden={isFile}>
          <span className="field-label">{action === "create" ? t("机密内容", "Secret value") : t("新机密内容", "New secret value")}</span>
          <input name="secret" type="password" required disabled={busy || isFile} autoComplete="new-password" spellCheck={false} />
        </label>}
        {writesValue && isFile && <div className="secret-file-note">
          <Icon name="file" />{t("保存时选择本机文件，大小不超过 16 MiB。", "Choose a local file up to 16 MiB when saving.")}
        </div>}
        <div className="secret-explanation">
          <Icon name="lock" className="sm" />
          <span>{action === "policy" ? t("只能收紧主机权限。禁止 AI 使用会撤销此键的已有授权。", "Host restrictions always apply. Blocking AI revokes existing grants.")
            : action === "create" ? t("仅在本机加密保存，不授予写入权限。", "Encrypted locally. No write permission is granted.")
            : action === "replace" ? t("替换本机值，保留授权。不会自动更新服务器。", "Replace locally and keep grants. Server files will not change.")
            : action === "delete" ? t("删除本机条目并撤销授权。已有服务器副本不变，曾获授权的旧值加密保留，仅用于脱敏。", "Delete the entry and revoke grants. Server copies remain. Previously authorized values are retained encrypted for masking only.")
            : t("撤销此键的全部使用授权，不删除服务器文件。", "Revoke all grants for this key. Server files remain.")}</span>
        </div>
      </div>
      {error && !discard && <div role="alert">{error}</div>}
      {discard ? <div className="dialog-foot" key="discard">
        <strong role="alert">{t("放弃未保存的内容？", "Discard unsaved changes?")}</strong>
        <button type="button" className="btn" autoFocus onClick={() => setDiscard(false)}>{t("继续编辑", "Keep editing")}</button>
        <button type="button" className="btn danger" onClick={close}>{t("放弃更改", "Discard changes")}</button>
      </div> : <div className="dialog-foot" key="actions">
        <button type="button" className="btn" disabled={busy} onClick={requestClose}>{t("取消", "Cancel")}</button>
        <button type="submit" className={writesValue || action === "policy" ? "btn primary" : "btn danger"} disabled={busy}>
          {busy ? t("处理中…", "Working…")
            : writesValue && isFile ? t("选择文件并保存", "Choose file and save")
            : action === "policy" ? t("保存策略", "Save policy")
            : action === "create" ? t("保存机密", "Save secret") : title}
        </button>
      </div>}
    </form>
  </Modal>;
}
