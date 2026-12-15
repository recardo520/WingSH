import { useState } from "react";
import { desktopCall, errorText } from "../../api";
import type { core_SSHImportPreview, core_SSHImportResult } from "../../api/desktopContract";
import { translateBackendText, useI18n, type Locale } from "../../shared/i18n";
import { useCoreActions } from "../../app/state/coreStore";
import { useDirtyGuard } from "../../app/state/stores/dirtyGuardStore";
import { HostTransfer } from "./HostTransfer";

// Match the effective HostName, not a user-defined alias or the SSH username.
const gitEndpoints = new Set([
  "github.com", "ssh.github.com", "gitlab.com", "altssh.gitlab.com",
  "bitbucket.org", "altssh.bitbucket.org", "gitee.com", "ssh.gitee.com",
]);

function adaptPreview(data: core_SSHImportPreview) {
  const candidates = (data.candidates ?? []).map(item => ({
    ...item,
    gitService: gitEndpoints.has(item.address.toLowerCase().replace(/\.$/, "")),
  }));
  return { ...data, candidates, gitAliases: new Set(candidates.filter(c => c.gitService).map(c => c.alias)) };
}
type Preview = ReturnType<typeof adaptPreview>;

// Only group the two advisory messages from sshconfig.Parse; keep blocking reasons intact.
function previewWarnings(warnings: string[] | null, locale: Locale) {
  const messages: string[] = [];
  const groups = new Map<string, string[]>();
  for (const warning of new Set(warnings)) {
    const match = warning.match(/^(\w+) 未导入，使用 WingSH (自身的凭据管理、固定身份与禁用转发策略|自身设置)$/);
    if (!match) {
      messages.push(translateBackendText(warning, locale));
      continue;
    }
    const [, key, reason] = match;
    const keys = groups.get(reason) ?? [];
    keys.push(key);
    groups.set(reason, keys);
  }
  for (const [reason, keys] of groups) {
    if (locale === "en") {
      const policy = reason === "自身设置" ? "its own settings" : "its own credential management, pinned identities and disabled forwarding";
      messages.push(`Not imported: ${keys.join(", ")}. WingSH uses ${policy}.`);
    } else {
      messages.push(`${keys.join("、")} 未导入，使用 WingSH ${reason}`);
    }
  }
  return messages;
}

export function SSHImport({ guardScope = "settings" }: { guardScope?: string } = {}) {
  const { t, locale } = useI18n();
  const { refresh } = useCoreActions();
  const [path, setPath] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [showGit, setShowGit] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<core_SSHImportResult[]>([]);
  useDirtyGuard("ssh-import", guardScope, {
    dirty: Boolean(path || selected.length),
    busy,
  });

  const changePath = (value: string) => {
    setPath(value);
    setPreview(null);
    setSelected([]);
    setShowGit(false);
    setResult([]);
    setError("");
  };

  const load = async (pickFile: boolean) => {
    if (busy) return;
    setBusy(true);
    try {
      const target = pickFile ? await desktopCall("PickSSHFile", "config", path) : path;
      if (pickFile && !target) return;
      changePath(target);
      setPreview(adaptPreview(await desktopCall("SSHImportPreview", target)));
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  const candidates = preview?.candidates ?? [];
  const visible = candidates.filter(c => showGit || !c.gitService);
  const gitCount = preview?.gitAliases.size ?? 0;
  const selectableAliases = visible.filter(c => c.supported && !c.conflict).map(c => c.alias);
  const allSelected = selectableAliases.length > 0 && selectableAliases.every(alias => selected.includes(alias));

  const toggleGit = () => {
    if (showGit && preview) {
      setSelected(values => values.filter(alias => !preview.gitAliases.has(alias)));
    }
    setShowGit(!showGit);
  };

  const apply = async () => {
    if (!preview || busy || !selected.length) return;
    setBusy(true);
    setError("");
    try {
      const results = await desktopCall("SSHImportApply", preview.path, preview.digest, selected) ?? [];
      setResult(results);
      setSelected([]);
      if (!results.some(item => item.error)) {
        setPreview(null);
        setPath("");
      }
      await refresh();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  return <><HostTransfer guardScope={guardScope} /><div className="inset-group ops-form ssh-import"><div className="inset-block">
    <h3>{t("SSH 配置导入与手动同步", "SSH Config Import & Manual Sync")}</h3>
    <p className="footnote">{t("选择配置文件即可预览，或留空后点击「读取并预览」使用默认配置。只导入或同步勾选的主机。", "Choose a file to preview it, or leave the path blank and click Load & Preview to use the default config. Only checked hosts are imported or synced.")}</p>
    <div className="field">
      <label htmlFor="ssh-import-path">{t("配置路径", "Config path")}</label>
      <div className="input-with-btn">
        <input id="ssh-import-path" className="native-input" value={path} disabled={busy} onChange={e => changePath(e.target.value)} placeholder={t("留空使用 ~/.ssh/config", "Leave blank for ~/.ssh/config")} />
        <button type="button" className="btn sm" disabled={busy} onClick={() => void load(true)}>{t("选择文件…", "Choose file…")}</button>
        <button type="button" className="btn sm" disabled={busy} onClick={() => void load(false)}>{busy ? t("处理中…", "Loading…") : t("读取并预览", "Load & Preview")}</button>
      </div>
    </div>
    {preview && <>
      {preview.path !== path && <p className="mono footnote">{preview.path}</p>}
      {preview.warnings?.map((warning, index) => <p className="msg-warn" key={index} role="status">{translateBackendText(warning, locale)}</p>)}
      <div className="ssh-import-actions">
        {gitCount > 0 && (
          <button type="button" className="link-btn subtle" aria-expanded={showGit} disabled={busy} onClick={toggleGit}>
            {showGit ? t("收起 Git 服务 ({count})", "Hide Git services ({count})", { count: gitCount }) : t("显示 Git 服务 ({count})", "Show Git services ({count})", { count: gitCount })}
          </button>
        )}
        {selectableAliases.length > 1 && (
          <button type="button" className="link-btn subtle" disabled={busy} onClick={() => setSelected(allSelected ? [] : selectableAliases)}>
            {allSelected ? t("取消全选", "Clear selection") : t("全选可用 ({count})", "Select all ({count})", { count: selectableAliases.length })}
          </button>
        )}
      </div>
      {!candidates.length && <p className="footnote">{t("未找到可导入的具体主机（通配项仅作为默认参数）。", "No concrete hosts found to import (wildcard blocks apply only as defaults).")}</p>}
      {visible.map(candidate => <div className="inset-block" key={candidate.alias}>
        <label>
          <input type="checkbox" disabled={busy || !candidate.supported || Boolean(candidate.conflict)} checked={selected.includes(candidate.alias)} onChange={e => setSelected(values => e.target.checked ? [...values, candidate.alias] : values.filter(value => value !== candidate.alias))} />
          <strong>{candidate.alias}</strong> · {candidate.conflict || !candidate.supported
            ? t("不可导入", "Unavailable")
            : candidate.existing_id ? t("同步已导入主机", "Update imported host") : t("待导入", "Pending import")}
        </label>
        <p className="mono footnote">{candidate.user}@{candidate.address}:{candidate.port}{candidate.jump ? t(" 经 {jump}", " via {jump}", { jump: candidate.jump }) : ""}</p>
        {candidate.conflict && <p className="msg-error">{translateBackendText(candidate.conflict, locale)}</p>}
        {previewWarnings(candidate.warnings, locale).map(warning => <p className="footnote" key={warning}>{warning}</p>)}
      </div>)}
      {visible.length > 0 && <button type="button" className="btn primary" disabled={busy || !selected.length} onClick={() => void apply()}>{t("导入 / 同步所选 {count} 台主机", "Import / Sync {count} Selected", { count: selected.length })}</button>}
    </>}
    {result.map(item => <p key={item.alias} className={item.error ? "msg-error" : "msg-notice"}>{item.alias}{t("：", ": ")}{item.error ? translateBackendText(item.error, locale) : t("已保存；首次连接仍需核验指纹", "Saved; fingerprint verification is still required on first connection")}</p>)}
    {error && <p className="msg-error" role="alert">{translateBackendText(error, locale)}</p>}
  </div></div></>;
}
