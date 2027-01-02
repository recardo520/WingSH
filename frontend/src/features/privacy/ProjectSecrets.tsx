import { DataTable, Toolbar } from "../../shared/patterns";
import { Button, ButtonBase, LinkButton, Select } from "../../shared/ui/Controls";
import { useEffect, useRef, useState } from "react";
import { desktopCall, errorText } from "../../api";
import type { core_SecretDecision as Decision, core_SecretSummary as Entry, protocol_SecretTarget as Target } from "../../api/desktopContract";
import { useActiveWorkspace, useCoreActions, useCoreDataStore } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/stores/navigationStore";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { ActionMenu } from "../../shared/ui/ActionMenu";
import { secretKinds, secretPolicies } from "./secretKinds";
import { SecretEditor, type SecretEdit } from "./SecretEditor";
import { SecretTransfer } from "./SecretTransfer";

function destination(target: Target) {
  return target.path + (target.field ? " → " + target.field : "");
}

export function SecretLockBanner() {
  const { t } = useI18n();
  const secrets = useCoreDataStore(s => s.snapshot?.project_secrets);
  const visible = useNavigationStore(s => s.mainView === "privacy" && s.privacySubtab === "secrets");
  const open = useNavigationStore(s => s.openPrivacy);
  if (visible || !secrets?.locked) return null;
  return <div className="global-alerts"><div className="global-alert warn" role="status">
    <Icon name="shield" className="sm" />
    <div className="global-alert-text">{t("项目保险库已锁定，AI 操作已暂停。", "Project Vault is locked. AI operations paused.")}</div>
    <Button size="sm" onClick={() => open("secrets")}>{t("查看", "Review")}</Button>
  </div></div>;
}

function SavedEntry({ entry, busy, edit }: { entry: Entry; busy: boolean; edit: (target: SecretEdit, opener: HTMLButtonElement | null) => void }) {
  const { t } = useI18n();
  const hosts = useCoreDataStore(s => s.snapshot?.hosts);
  const [expanded, setExpanded] = useState(false);
  const menu = useRef<HTMLTableCellElement>(null);
  const open = (action: "replace" | "revoke" | "delete" | "policy") => edit({ action, entry }, menu.current?.querySelector("button") ?? null);
  const grants = entry.locations ?? [];
  const type = secretKinds(t)[entry.type];
  return <>
    <tr>
      <th scope="row">
        <strong className="mono">{entry.key}</strong>
        <span className="secret-purpose">{entry.purpose}</span>
        <span className="secret-compact">{type} · v{entry.version}</span>
      </th>
      <td className="secret-type">{type}</td>
      <td className="secret-version num">v{entry.version}</td>
      <td><LinkButton disabled={busy} onClick={() => open("policy")}>
        {secretPolicies(t)[entry.policy || "follow"]}
      </LinkButton><br />{grants.length ? <ButtonBase className="secret-grants" aria-expanded={expanded}
        onClick={() => setExpanded(v => !v)}>
        {t("已记住范围 · {n}", "Remembered scopes · {n}", { n: grants.length })}
        <Icon name="chevronDown" className="sm" />
      </ButtonBase> : <span>{t("未记住范围", "No remembered scopes")}</span>}</td>
      <td ref={menu} className="secret-more">
        <ActionMenu label={t("{key} 的操作", "Actions for {key}", { key: entry.key })} items={[
          { label: t("审批策略", "Approval policy"), icon: "shield", disabled: busy, onSelect: () => open("policy") },
          { label: t("替换", "Replace"), icon: "edit", disabled: busy, onSelect: () => open("replace") },
          { label: t("撤销已记住的范围", "Revoke remembered scopes"), icon: "shield", disabled: busy || !grants.length, onSelect: () => open("revoke") },
          { label: t("删除", "Delete"), icon: "trash", disabled: busy, onSelect: () => open("delete") },
        ]} />
      </td>
    </tr>
    {expanded && grants.length > 0 && <tr className="secret-locations"><td colSpan={5}>
      {grants.map(location => <div key={JSON.stringify([location.host, location.target])}>
        <Icon name="server" className="sm" />
        <span>{hosts?.find(h => h.id === location.host)?.name ?? location.host}</span>
        <code>{destination(location.target)}</code>
      </div>)}
    </td></tr>}
  </>;
}

export function ProjectSecrets() {
  const { t } = useI18n();
  const { refresh } = useCoreActions();
  const active = useActiveWorkspace();
  const snapshot = useCoreDataStore(s => s.snapshot);
  const data = snapshot?.project_secrets;
  const entries = data?.entries ?? [];
  const [editor, setEditor] = useState<SecretEdit>();
  const [transfer, setTransfer] = useState<"import" | "export">();
  const [notice, setNotice] = useState("");
  const [selected, setSelected] = useState("");
  const [env, setEnv] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const workspace = snapshot?.workspaces.find(w => w.id === selected)?.id || active?.id || entries[0]?.workspace || snapshot?.workspaces[0]?.id;
  const scoped = entries.filter(e => e.workspace === workspace);
  const environments = [...new Set(scoped.map(e => e.environment))];
  const environment = environments.includes(env) ? env : environments[0];
  const rows = scoped.filter(e => e.environment === environment);
  const editorWorkspace = editor?.action === "create" ? editor.workspace : editor?.entry.workspace;
  const add = useRef<HTMLButtonElement>(null);
  const opener = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (data?.locked) {
      setEditor(undefined);
      setTransfer(undefined);
      opener.current = null;
    } else if (!editor && !busy && opener.current) {
      const target = opener.current.isConnected ? opener.current : add.current;
      target?.focus();
      opener.current = null;
    }
  }, [data?.locked, editor, busy]);

  function edit(target: SecretEdit, button: HTMLButtonElement | null) {
    opener.current = button;
    setError(""); setNotice("");
    setEditor(target);
  }
  async function refreshList() {
    if (!await refresh()) setError(t("操作已完成，但列表刷新失败。请重新加载。", "Operation completed, but the list could not refresh. Please reload."));
  }
  function transferred(count: number, project: string, name: string) {
    setTransfer(undefined);
    setNotice(transfer === "import"
      ? t("已导入 {n} 项机密。未导入使用范围，后续操作按主机和机密策略判断。", "Imported {n} secrets without target grants. Future operations follow host and secret policies.", { n: count })
      : t("已加密导出 {n} 项机密。", "Exported {n} encrypted secrets.", { n: count }));
    if (transfer === "import") {
      setSelected(project);
      setEnv(name);
      setBusy(true);
      void refreshList().catch(e => setError(errorText(e))).finally(() => setBusy(false));
    }
  }
  function openTransfer(mode: "import" | "export") {
    setError(""); setNotice(""); setTransfer(mode);
  }
  async function decide(d?: Decision) {
    if (busy) return;
    setError(""); setNotice(""); setBusy(true);
    try {
      if (d) {
        await desktopCall("DecideProjectSecrets", d);
        // A committed write must not be resubmitted if the following refresh fails.
        setEditor(undefined);
        if (d.action === "create" && d.environment) {
          setSelected(d.id);
          setEnv(d.environment);
        }
      } else await desktopCall("UnlockProjectSecrets");
      await refreshList();
    } catch (e) {
      setError(errorText(e));
    } finally { setBusy(false); }
  }
  const addButton = workspace && <Button ref={add} variant="primary" disabled={busy}
    onClick={e => edit({ action: "create", workspace, environment }, e.currentTarget)}>
    <Icon name="plus" />{t("新增机密", "New secret")}
  </Button>;

  return <section className="pv-stats-stack project-secrets" aria-busy={busy}>
    {!editor && error && <div role="alert">{error}</div>}
    {data?.locked ? <Button disabled={busy} onClick={() => void decide()}>{t("解锁系统凭据", "Unlock system credentials")}</Button> : <>
      {workspace && <Toolbar layout="split" className="secret-toolbar">
        <Toolbar className="secret-filters">
          <label>{t("项目", "Project")}
            <Select value={workspace} disabled={busy}
              onChange={e => { setSelected(e.target.value); setEnv(""); setNotice(""); setError(""); }}>
              {snapshot?.workspaces.map(w => <option key={w.id} value={w.id}>{w.name}</option>)}
            </Select>
          </label>
          {environments.length > 0 && <label>{t("环境", "Environment")}
            <Select value={environment} disabled={busy}
              onChange={e => { setEnv(e.target.value); setNotice(""); setError(""); }}>
              {environments.map(name => <option key={name}>{name}</option>)}
            </Select>
          </label>}
        </Toolbar>
        <Toolbar className="secret-actions">
          <Button disabled={busy} onClick={() => openTransfer("import")}>{t("导入", "Import")}</Button>
          <Button disabled={busy || !environment} onClick={() => openTransfer("export")}>{t("导出", "Export")}</Button>
          {rows.length > 0 && addButton}
        </Toolbar>
      </Toolbar>}
      {notice && <div role="status">{notice}</div>}
      {transfer && workspace && <SecretTransfer mode={transfer} workspace={workspace} environment={environment ?? ""}
        entries={entries} close={() => setTransfer(undefined)} done={transferred} />}
      {editor && <SecretEditor edit={editor} busy={busy} decide={decide} error={error} clearError={() => setError("")}
        projectName={snapshot?.workspaces.find(w => w.id === editorWorkspace)?.name ?? editorWorkspace ?? ""}
        close={() => { setEditor(undefined); setError(""); }} />}
      {rows.length ? <DataTable className="secret-list" aria-label={t("已保存的机密", "Saved secrets")}
        headers={<>
          <th scope="col">{t("键名", "Key name")}</th>
          <th scope="col" className="secret-type">{t("类型", "Type")}</th>
          <th scope="col" className="secret-version">{t("版本", "Version")}</th>
          <th scope="col" className="secret-access">{t("使用授权", "Access")}</th>
          <th scope="col" className="secret-more"><span className="sr-only">{t("操作", "Actions")}</span></th>
        </>}
      >{rows.map(entry => <SavedEntry key={entry.id} entry={entry} busy={busy} edit={edit} />)}
      </DataTable> : <div className="secret-empty">
        <Icon name="lock" />
        <strong>{workspace ? t("暂无机密", "No secrets yet") : t("暂无项目", "No projects yet")}</strong>
        <p>{workspace ? t("在本机加密保存此项目的账号密码、密钥和文件。", "Store usernames and passwords, keys and files for this project encrypted on this device.")
          : t("请先创建项目，再添加或导入机密。", "Create a project before adding or importing secrets.")}</p>
        {addButton}
      </div>}
    </>}
  </section>;
}
