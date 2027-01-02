import { Button, Checkbox, Input, LinkButton, Select } from "../../shared/ui/Controls";
import { useRef, useState, type FormEvent } from "react";
import { desktopCall, errorText } from "../../api";
import type { core_SecretBundlePreview as Preview, core_SecretBundleSelection as Selection, core_SecretSummary as Entry } from "../../api/desktopContract";
import { useCoreDataStore } from "../../app/state/coreStore";
import { useI18n } from "../../shared/i18n";
import { secretKinds } from "./secretKinds";
import { Modal } from "../../shared/patterns/Modal";

type Props = {
  mode: "import" | "export";
  workspace: string;
  environment: string;
  entries: Entry[];
  close: () => void;
  done: (count: number, workspace: string, environment: string) => void;
};

export function SecretTransfer({ mode, workspace, environment, entries, close, done }: Props) {
  const { t } = useI18n();
  const workspaces = useCoreDataStore(s => s.snapshot?.workspaces ?? []);
  const importing = mode === "import";
  const [target, setTarget] = useState(workspace);
  const [env, setEnv] = useState(environment);
  const [path, setPath] = useState("");
  const [preview, setPreview] = useState<Preview>();
  const [choices, setChoices] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const password = useRef<HTMLInputElement>(null);
  const confirmation = useRef<HTMLInputElement>(null);
  const project = workspaces.find(w => w.id === target);
  const local = entries.filter(e => e.workspace === target && e.environment === env);
  const existing = new Map(local.map(e => [e.key, e]));
  const items = importing ? preview?.items ?? [] : local;
  const rows = items.map(item => {
    const current = existing.get(item.key);
    const conflict = importing && !!current;
    // A newly rotated or recreated entry must never inherit a checked box.
    const token = JSON.stringify([item.key, current?.id, current?.version]);
    const checked = choices[token] ?? (importing && !conflict);
    const selection: Selection = current
      ? { key: item.key, id: current.id, version: current.version }
      : { key: item.key };
    return { item, token, conflict, checked, selection };
  });
  const selected = rows.filter(row => row.checked);
  const overwrites = selected.filter(row => row.conflict).length;
  const all = rows.every(row => row.checked || row.conflict);
  const ready = !importing || !!preview;

  async function choose() {
    setError("");
    setBusy(true);
    try {
      const next = await desktopCall("PickSSHFile", "secret_bundle", path);
      if (!next) return;
      setPath(next);
      setPreview(undefined);
      setChoices({});
      if (password.current) {
        password.current.value = "";
        password.current.focus();
      }
    } catch (e) {
      setError(errorText(e));
    } finally { setBusy(false); }
  }

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy || !password.current) return;
    const passphrase = password.current.value;
    setError("");
    if (!importing) {
      if ([...passphrase].length < 8 || new TextEncoder().encode(passphrase).length > 1024) {
        setError(t("口令至少 8 个字符，最多 1024 字节。", "Use at least 8 characters and at most 1024 bytes."));
        return;
      }
      if (passphrase !== confirmation.current?.value) {
        setError(t("两次输入的口令不一致。", "Passphrases do not match."));
        return;
      }
    }
    setBusy(true);
    try {
      if (importing && !preview) {
        const result = await desktopCall("PreviewSecretBundle", path, passphrase);
        setPreview(result);
        setEnv(result.environment);
        setChoices({});
        return;
      }
      if (!project || !selected.length) return;
      const refs = selected.map(row => row.selection);
      const count = preview
        ? await desktopCall("ImportSecretBundle", path, passphrase, preview.digest, target, env, refs)
        : await desktopCall("ExportSecretBundle", target, env, refs, passphrase);
      if (count) done(count, target, env);
    } catch (e) {
      setError(errorText(e));
    } finally { setBusy(false); }
  }

  return <Modal title={importing ? t("导入到项目保险库", "Import into Project Vault") : t("从项目保险库导出", "Export from Project Vault")}
    close={close} busy={busy} className="secret-transfer">
    <form onSubmit={submit} autoComplete="off">
      <div className="dialog-body">
        {importing ? <>
          <div className="secret-transfer-bar">
            <Button size="sm" disabled={busy} onClick={() => void choose()}>{t("选择 .wingsh 文件", "Choose .wingsh file")}</Button>
            <span>{path.split(/[\\/]/).pop()}</span>
          </div>
          {preview && <>
            <p>{t("来源", "Source")} · {preview.workspace} / {preview.environment}</p>
            <div className="secret-transfer-target">
              <label>{t("目标项目", "Destination project")}
                <Select disabled={busy} required value={project?.id ?? ""} onChange={e => { setTarget(e.target.value); setChoices({}); }}>
                  {!project && <option value="">{t("请选择项目", "Choose project")}</option>}
                  {workspaces.map(w => <option key={w.id} value={w.id}>{w.name}</option>)}
                </Select>
              </label>
              <label>{t("目标环境", "Destination environment")}
                <Input required disabled={busy} value={env} pattern="[A-Za-z0-9][A-Za-z0-9_\-]{0,47}"
                  onChange={e => { setEnv(e.target.value); setChoices({}); }} />
              </label>
            </div>
          </>}
        </> : <strong>{project?.name} / {env}</strong>}
        {ready && <>
          <div className="secret-transfer-bar">
            <strong>{t("已选择 {n} 项", "{n} selected", { n: selected.length })}</strong>
            <LinkButton disabled={busy || !rows.some(row => !row.conflict)}
              onClick={() => setChoices(Object.fromEntries(rows.map(r => [r.token, r.conflict ? r.checked : !all])))}>
              {rows.some(row => row.conflict)
                ? all ? t("取消选择无冲突项", "Clear non-conflicts") : t("全选无冲突项", "Select non-conflicts")
                : all ? t("取消全选", "Clear selection") : t("全选", "Select all")}
            </LinkButton>
          </div>
          <div className="secret-transfer-list">
            {rows.map(({ item, token, checked, conflict }) => <label key={token}>
              <Checkbox checked={checked} disabled={busy} aria-label={item.key}
                onChange={e => setChoices({ ...choices, [token]: e.target.checked })} />
              <span><strong>{item.key}</strong><small>{item.purpose}</small></span>
              <span>{secretKinds(t)[item.type]}</span>
              {conflict && <strong className="secret-conflict">{checked ? t("将覆盖", "Overwrite") : t("同名 · 跳过", "Exists · Skip")}</strong>}
            </label>)}
          </div>
        </>}
        <div className="secret-transfer-target" hidden={!!preview}>
          <label>{importing ? t("解密口令", "Passphrase") : t("加密口令", "Passphrase")}
            <Input ref={password} type="password" required readOnly={busy} autoComplete="new-password"
              placeholder={importing ? "" : t("至少 8 个字符", "At least 8 characters")} />
          </label>
          {!importing && <label>{t("确认口令", "Confirm passphrase")}
            <Input ref={confirmation} type="password" required readOnly={busy} autoComplete="new-password" />
          </label>}
        </div>
        <p className="footnote">{importing
          ? t("只保存到本机，不写服务器。同名项默认跳过，勾选即覆盖并撤销已记住的范围。后续操作按主机和机密策略判断。", "Local only. Existing keys are skipped unless checked. Overwrites revoke remembered scopes. Future operations follow host and secret policies.")
          : t("仅导出当前内容，不包含历史版本或写入授权。请保管好口令，遗失后无法恢复。", "Current values only. History and grants are excluded. A lost passphrase cannot be recovered.")}</p>
        {error && <p role="alert">{error}</p>}
      </div>
      <div className="dialog-foot">
        {preview && <LinkButton className="dialog-foot-left" disabled={busy}
          onClick={() => { setPreview(undefined); setError(""); }}>{t("重新预览", "Review again")}</LinkButton>}
        <Button disabled={busy} onClick={close}>{t("取消", "Cancel")}</Button>
        <Button variant="primary" disabled={busy || (ready ? !project || !selected.length : !path)} type="submit">
          {!importing ? t("导出加密文件…", "Export encrypted file…") : !preview ? t("解密预览", "Decrypt preview")
            : overwrites ? t("导入并覆盖 {n} 项", "Import and overwrite {n}", { n: overwrites }) : t("确认导入", "Import selected")}
        </Button>
      </div>
    </form>
  </Modal>;
}
