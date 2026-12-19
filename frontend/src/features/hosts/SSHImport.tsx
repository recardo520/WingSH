import { FormField } from "../../shared/patterns";
import { Button, Checkbox, IconButton, Input, LinkButton, SegmentedControl } from "../../shared/ui/Controls";
import * as Tabs from "@radix-ui/react-tabs";
import { useState } from "react";
import { desktopCall, errorText } from "../../api";
import type { core_SSHImportPreview, core_SSHImportResult } from "../../api/desktopContract";
import { translateBackendText, useI18n, type Locale } from "../../shared/i18n";
import { useCoreActions } from "../../app/state/coreStore";
import { useDirtyGuard, useScopeBusy } from "../../app/state/stores/dirtyGuardStore";
import { Icon } from "../../shared/ui/Icon";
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

export function SSHImport({ guardScope = "settings", inert }: { guardScope?: string; inert?: boolean } = {}) {
  const { t, locale } = useI18n();
  const { refresh } = useCoreActions();
  const scopeBusy = useScopeBusy(guardScope);
  const [path, setPath] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [showGit, setShowGit] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [pending, setPending] = useState<"pick" | "preview" | "apply" | null>(null);
  const busy = pending !== null;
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
    setPending(pickFile ? "pick" : "preview");
    try {
      const target = pickFile ? await desktopCall("PickSSHFile", "config", path) : path;
      if (pickFile && !target) return;
      changePath(target);
      setPreview(adaptPreview(await desktopCall("SSHImportPreview", target)));
    } catch (err) {
      setError(errorText(err));
    } finally {
      setPending(null);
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
    setPending("apply");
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
      setPending(null);
    }
  };

  return <Tabs.Root className="transfer-pane" defaultValue="import" inert={inert}>
    <div className="transfer-heading">
      <h3 className="settings-page-title" id="transfer-title">{t("导入与导出", "Import & Export")}</h3>
      <Tabs.List asChild aria-labelledby="transfer-title">
        <SegmentedControl role="tablist" className="transfer-tabs">
          <Tabs.Trigger disabled={scopeBusy} value="import">{t("导入主机", "Import hosts")}</Tabs.Trigger>
          <Tabs.Trigger disabled={scopeBusy} value="export">{t("导出主机", "Export hosts")}</Tabs.Trigger>
        </SegmentedControl>
      </Tabs.List>
    </div>
    <HostTransfer guardScope={guardScope}>
      <div className="ssh-import" aria-busy={busy}>
        {!preview && result.length > 0 ? <div className="transfer-result">
          <div role="status">
            <span className="transfer-check"><Icon name="check" /></span>
            <h3>{t("已保存 {count} 台主机", "Saved {count} hosts", { count: result.length })}</h3>
            <p className="footnote">{t("首次连接仍需核验指纹。", "Verify the fingerprint on first connection.")}</p>
            <p className="mono footnote">{result.map(item => item.alias).join(t("、", ", "))}</p>
          </div>
          <Button variant="plain" disabled={busy} onClick={() => changePath("")}>{t("继续导入", "Import another file")}</Button>
        </div> : <>
          <FormField htmlFor="ssh-import-path" label={t("配置文件", "Config file")}>
            <div className="input-with-btn">
              <div className="ssh-path">
                <Input id="ssh-import-path" className="mono" value={path} disabled={busy}
                  onChange={e => changePath(e.target.value)} placeholder="~/.ssh/config" aria-describedby="ssh-path-help" />
                <IconButton loading={pending === "pick"} disabled={busy} onClick={() => void load(true)}
                  aria-label={t("选择文件…", "Choose file…")} title={t("选择文件并预览", "Choose a file to preview")}>
                  <Icon name="folderOpen" />
                </IconButton>
              </div>
              <Button variant={preview && visible.length ? "secondary" : "primary"} loading={pending === "preview"} disabled={busy} onClick={() => void load(false)}>
                {pending === "preview" ? t("处理中…", "Working…") : t("读取并预览", "Load & Preview")}
              </Button>
            </div>
            <p className={preview ? "sr-only" : "footnote"} id="ssh-path-help">{t("留空读取 ~/.ssh/config，选择其他文件后自动预览。", "Leave blank for ~/.ssh/config. Choosing a file previews it automatically.")}</p>
          </FormField>
        </>}
        {preview && <>
          {preview.path !== path && <p className="mono footnote">{preview.path}</p>}
          {preview.warnings?.map((warning, index) => <p className="msg-warn" key={index} role="status">{translateBackendText(warning, locale)}</p>)}
          <div className="ssh-import-actions">
            {gitCount > 0 && (
              <LinkButton tone="subtle" aria-expanded={showGit} disabled={busy} onClick={toggleGit}>
                {showGit ? t("收起 Git 服务 ({count})", "Hide Git services ({count})", { count: gitCount }) : t("显示 Git 服务 ({count})", "Show Git services ({count})", { count: gitCount })}
              </LinkButton>
            )}
            {selectableAliases.length > 1 && (
              <LinkButton tone="subtle" disabled={busy} onClick={() => setSelected(allSelected ? [] : selectableAliases)}>
                {allSelected ? t("取消全选", "Clear selection") : t("全选可用 ({count})", "Select all ({count})", { count: selectableAliases.length })}
              </LinkButton>
            )}
          </div>
          {!candidates.length && <p className="footnote">{t("未找到可导入的具体主机（通配项仅作为默认参数）。", "No concrete hosts found to import (wildcard blocks apply only as defaults).")}</p>}
          {visible.length > 0 && <div className="ssh-choices" role="group" aria-label={t("选择要导入或同步的主机", "Select hosts to import or sync")}>
            {visible.map(candidate => <div className="inset-block" key={candidate.alias}>
              <label>
                <Checkbox disabled={busy || !candidate.supported || Boolean(candidate.conflict)} checked={selected.includes(candidate.alias)} onChange={e => setSelected(values => e.target.checked ? [...values, candidate.alias] : values.filter(value => value !== candidate.alias))} />
                <strong>{candidate.alias}</strong> · {candidate.conflict || !candidate.supported
                  ? t("不可导入", "Unavailable")
                  : candidate.existing_id ? t("同步已导入主机", "Update imported host") : t("待导入", "Pending import")}
              </label>
              <p className="mono footnote">{candidate.user}@{candidate.address}:{candidate.port}{candidate.jump ? t(" 经 {jump}", " via {jump}", { jump: candidate.jump }) : ""}</p>
              {candidate.has_proxy && <p className="footnote">{t("ProxyCommand · 展开后第 {line} 行 · 导入后需在主机设置确认", "ProxyCommand · expanded line {line} · review in host settings after import", { line: candidate.route_line ?? 0 })}</p>}
              {candidate.conflict && <p className="msg-error">{translateBackendText(candidate.conflict, locale)}</p>}
              {previewWarnings(candidate.warnings, locale).map(warning => <p className="footnote" key={warning}>{warning}</p>)}
            </div>)}
          </div>}
          {visible.length > 0 && <Button variant="primary" loading={pending === "apply"} disabled={busy || !selected.length} onClick={() => void apply()}>{t("导入 / 同步所选 {count} 台主机", "Import / Sync {count} Selected", { count: selected.length })}</Button>}
        </>}
        {preview && result.map(item => <p key={item.alias} className={item.error ? "msg-error" : "msg-notice"}>{item.alias}{t("：", ": ")}{item.error ? translateBackendText(item.error, locale) : t("已保存；首次连接仍需核验指纹", "Saved; fingerprint verification is still required on first connection")}</p>)}
        {error && <p className="msg-error" role="alert">{translateBackendText(error, locale)}</p>}
      </div>
    </HostTransfer>
  </Tabs.Root>;
}
