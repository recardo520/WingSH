import { FormField } from "../../shared/patterns";
import { Button, Checkbox, IconButton, Input, LinkButton, Radio, Select } from "../../shared/ui/Controls";
import * as Tabs from "@radix-ui/react-tabs";
import { Icon } from "../../shared/ui/Icon";
import { type ReactNode, useId, useRef, useState } from "react";
import { authMethodLabel, desktopCall, errorText } from "../../api";
import type { DesktopMethods } from "../../api/desktopContract";
import { useCoreActions, useCoreDataStore, usePreferencesStore } from "../../app/state/coreStore";
import { useDirtyGuard, useScopeBusy } from "../../app/state/stores/dirtyGuardStore";
import { translateBackendText, useI18n, type Locale } from "../../shared/i18n";

type BundlePreview = DesktopMethods["PreviewHostBundle"]["result"];
type ExportResult = DesktopMethods["ExportHostBundle"]["result"];
type ImportResult = DesktopMethods["ImportHostBundle"]["result"];
type TransferHost = {
  id: string;
  name: string;
  address: string;
  port: number;
  user: string;
  auth_method?: string;
  jump_host_id?: string;
  warnings?: string[] | null;
};

const warningSuffixes = [
  [": SSH Agent or hardware key must be available on the destination; reselect its socket if needed.", "：目标设备需提供 SSH Agent 或硬件密钥，必要时重新选择套接字。"],
  [": MFA challenges still require an interactive response.", "：MFA 验证仍需交互式响应。"],
  [": no private key is available; import a key before connecting.", "：缺少私钥，请先导入密钥再连接。"],
  [": no saved password; enter it when connecting.", "：未保存密码，请在连接时输入。"],
] as const;

const bundleMessages = new Map([
  ["Save the host bundle with a .wingsh extension", "请使用 .wingsh 扩展名保存主机文件。"],
  ["Required jump hosts were included automatically.", "已自动包含所需的跳板机。"],
  ["Select between 1 and 1000 hosts", "请选择 1 至 1000 台主机。"],
  ["Host selection contains duplicate or empty IDs", "主机选择无效，请重新选择。"],
  ["Invalid or duplicate host selection", "主机选择无效或重复，请重新预览并选择。"],
  ["Including jump hosts exceeds the 1000-host limit", "包含跳板机后超过 1000 台主机，请减少选择。"],
  ["A selected host was removed or the application is closing", "所选主机已被删除，或应用正在关闭，请刷新后重试。"],
  ["Cannot read a selected host's saved credential", "无法读取所选主机的已保存凭据，请检查凭据存储。"],
  ["Cannot read a selected host's private key; no bundle was exported", "无法读取所选主机的私钥，未导出文件。请检查私钥及访问权限。"],
  ["Selected host credentials exceed the bundle size limit", "所选主机凭据超过文件大小限制，请减少选择。"],
  ["Host bundle must be a regular file of at most 32 MiB", "请选择不超过 32 MiB 的普通文件。"],
  ["Invalid or unsupported host bundle contents", "主机文件内容无效或版本不受支持。"],
  ["Host bundle changed; preview it again before importing", "文件已变化，请重新预览后再导入。"],
  ["Host storage is unavailable", "主机存储不可用，请检查存储状态后重试。"],
  ["Target workspace no longer exists", "目标项目已不存在，请重新选择项目。"],
  ["hostbundle: invalid bundle or password", "文件无效或口令不正确。"],
  ["hostbundle: password must contain at least 8 Unicode characters and at most 1024 bytes", "口令至少 8 个字符，且最多 1024 字节。"],
  ["hostbundle: plaintext exceeds file size limit", "主机凭据超过文件大小限制，请减少选择。"],
  ["hostbundle: unable to generate salt", "无法生成加密随机数据，未导出文件。"],
  ["hostbundle: unable to initialize encryption", "无法初始化加密，未导出文件。"],
]);

const systemErrors = [
  [/(?:^|: )(?:permission denied|operation not permitted|access is denied\.?)$/i, "权限不足，请检查文件及目录的访问权限。"],
  [/(?:^|: )(?:no such file or directory|the system cannot find the (?:file|path) specified\.?)$/i, "文件或目录不存在，请检查路径。"],
  [/(?:^|: )(?:is a directory|not a directory)$/i, "文件路径类型不正确，请重新选择文件。"],
  [/(?:^|: )(?:read-only file system|the media is write protected\.?)$/i, "目标位置只读，请选择可写入的位置。"],
  [/no space left on device|database or disk is full|disk full|SQLITE_FULL/i, "存储空间不足，请释放空间后重试。"],
  [/database (?:table )?is (?:locked|busy)|SQLITE_BUSY|SQLITE_LOCKED/i, "主机数据库正忙，请稍后重试。"],
  [/readonly database|read-only database|SQLITE_READONLY/i, "主机数据库只读，请检查存储访问权限。"],
  [/database (?:is |connection is )?closed|SQLITE_CANTOPEN/i, "无法访问主机数据库，请检查存储状态。"],
  [/disk I\/O error|SQLITE_IOERR/i, "主机存储读写失败，请检查磁盘状态。"],
  [/UNIQUE constraint failed|PRIMARY KEY constraint failed/i, "主机记录发生冲突，未覆盖现有主机，请刷新后检查。"],
] as const;

function bundleText(text: string, locale: Locale) {
  if (locale !== "en") {
    // Match complete backend suffixes so host names (including colons) remain intact.
    for (const [suffix, translation] of warningSuffixes) {
      if (text.endsWith(suffix)) return text.slice(0, -suffix.length) + translation;
    }
    const translated = bundleMessages.get(text);
    if (translated) return translated;
  }
  return translateBackendText(text, locale);
}

function bundleErrorText(text: string, locale: Locale) {
  const translated = bundleText(text, locale);
  if (locale === "en" || translated !== text) return translated;
  for (const [pattern, message] of systemErrors) {
    if (!pattern.test(text)) continue;
    // Preserve the affected path while translating Go/OS error descriptions.
    const fileError = text.match(/^(?:open|stat|lstat|read|write|close|rename|chmod|mkdir|sync) (.+): [^:]+$/s);
    return fileError ? `${message}（${fileError[1]}）` : message;
  }
  return text;
}

function HostChoices({ hosts, selected, onChange, label }: {
  hosts: TransferHost[];
  selected: string[];
  onChange: (ids: string[]) => void;
  label: string;
}) {
  const { t, locale } = useI18n();
  const allSelected = hosts.length > 0 && hosts.every(host => selected.includes(host.id));
  return <div className="host-transfer-list">
    <div className="transfer-row">
      <strong>{label}</strong>
      <LinkButton tone="subtle" disabled={!hosts.length} onClick={() => onChange(allSelected ? [] : hosts.map(host => host.id))}>
        {allSelected ? t("取消全选", "Clear selection") : t("全选", "Select all")}
        {t("（已选 {count}）", " ({count} selected)", { count: selected.length })}
      </LinkButton>
    </div>
    <div className="host-transfer-choices" role="group" aria-label={label}>
      {hosts.map(host => {
        const method = host.auth_method;
        const auth = method === undefined || method === "" || method === "password" || method === "private_key" || method === "agent" || method === "keyboard_interactive"
          ? authMethodLabel(method) : method;
        const jump = host.jump_host_id && hosts.find(item => item.id === host.jump_host_id);
        return <div className="host-transfer-choice" key={host.id}>
          <label>
            <Checkbox checked={selected.includes(host.id)} onChange={event => onChange(event.target.checked ? [...selected, host.id] : selected.filter(id => id !== host.id))} />
            <span><strong>{host.name}</strong><span className="mono footnote">{host.user}@{host.address}:{host.port}</span></span>
            <span className="footnote">{auth}{host.jump_host_id ? t(" · 经 {jump}", " · via {jump}", { jump: jump ? jump.name : host.jump_host_id }) : ""}</span>
          </label>
          {host.warnings?.map((warning, index) => <p className="transfer-warning" key={index}>{bundleText(warning, locale)}</p>)}
        </div>;
      })}
    </div>
  </div>;
}

type TransferAction = "export" | "pick" | "preview" | "refresh" | "import";

export function HostTransfer({ guardScope, children }: { guardScope: string; children: ReactNode }) {
  const [source, setSource] = useState<"bundle" | "ssh">("bundle");
  const scopeBusy = useScopeBusy(guardScope);
  const { t, locale } = useI18n();
  const { refresh } = useCoreActions();
  const snapshot = useCoreDataStore(state => state.snapshot);
  const activeWorkspaceID = usePreferencesStore(state => state.activeWorkspaceId);
  const hosts = snapshot?.hosts ?? [];
  const workspaces = snapshot?.workspaces ?? [];
  const id = useId();
  const [exportIDs, setExportIDs] = useState<string[]>([]);
  const [exportPassword, setExportPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [exportResult, setExportResult] = useState<ExportResult | null>(null);
  const [exportError, setExportError] = useState("");
  const [path, setPath] = useState("");
  const pickerRef = useRef<HTMLButtonElement>(null);
  const [password, setPassword] = useState("");
  const [preview, setPreview] = useState<BundlePreview | null>(null);
  const [importIDs, setImportIDs] = useState<string[]>([]);
  // Until explicitly changed, follow the current project preference.
  const [workspaceID, setWorkspaceID] = useState<string | null>(null);
  const preferredWorkspaceID = workspaceID ?? activeWorkspaceID;
  const targetWorkspaceID = workspaces.some(workspace => workspace.id === preferredWorkspaceID) ? preferredWorkspaceID : "";
  const [importResult, setImportResult] = useState<ImportResult | null>(null);
  const [importError, setImportError] = useState("");
  const [refreshError, setRefreshError] = useState("");
  const [pending, setPending] = useState<TransferAction | null>(null);
  const busy = pending !== null;
  const busyRef = useRef(false);
  const exportable = hosts.filter(host => !host.proxy_version);
  const selectedExportIDs = exportIDs.filter(hostID => exportable.some(host => host.id === hostID));
  const exportPasswordTooLong = new TextEncoder().encode(exportPassword).byteLength > 1024;
  const importPasswordTooLong = new TextEncoder().encode(password).byteLength > 1024;
  const exportPasswordValid = exportPassword.trim().length > 0 && Array.from(exportPassword).length >= 8 && !exportPasswordTooLong;
  const importPasswordValid = Boolean(password) && !importPasswordTooLong;
  const passwordLimitMessage = t("口令不能超过 1024 字节（UTF-8）。", "Passphrase must not exceed 1024 bytes (UTF-8).");

  const resetImport = () => {
    setPreview(null);
    setImportIDs([]);
    setImportResult(null);
    setImportError("");
    setRefreshError("");
  };
  const resetExport = () => {
    setExportResult(null);
    setExportError("");
  };
  const begin = (action: TransferAction) => {
    if (busyRef.current) return false;
    busyRef.current = true;
    setPending(action);
    return true;
  };
  const finish = () => {
    busyRef.current = false;
    setPending(null);
  };

  useDirtyGuard(`host-transfer-${id}`, guardScope, {
    dirty: Boolean(exportIDs.length || exportPassword || confirmation || path || password || preview || workspaceID !== null),
    busy,
    discard: () => {
      setExportIDs([]);
      setExportPassword("");
      setConfirmation("");
      resetExport();
      setPath("");
      setPassword("");
      setWorkspaceID(null);
      resetImport();
    },
  });

  const exportBundle = async () => {
    if (!selectedExportIDs.length || selectedExportIDs.length > 1000 || !exportPasswordValid || confirmation !== exportPassword || !begin("export")) return;
    setExportError("");
    try {
      const result = await desktopCall("ExportHostBundle", selectedExportIDs, exportPassword);
      if (!result.path) return; // The native save dialog was cancelled.
      setExportResult(result);
      setExportPassword("");
      setConfirmation("");
      setExportIDs([]);
    } catch (error) {
      setExportError(errorText(error));
    } finally {
      finish();
    }
  };

  const changeFile = (next: string) => {
    if (next !== path) {
      setPassword("");
      setWorkspaceID(null);
    }
    setPath(next);
    resetImport();
  };

  const chooseFile = async () => {
    if (!begin("pick")) return;
    try {
      const chosen = await desktopCall("PickSSHFile", "host_bundle", path);
      if (!chosen) return;
      changeFile(chosen);
    } catch (error) {
      setImportError(errorText(error));
    } finally {
      finish();
    }
  };

  const loadPreview = async () => {
    if (!path.trim() || !importPasswordValid || !begin("preview")) return;
    resetImport();
    try {
      const data = await desktopCall("PreviewHostBundle", path, password);
      setPreview(data);
      setImportIDs((data.hosts ?? []).map(host => host.id));
    } catch (error) {
      setImportError(errorText(error));
    } finally {
      finish();
    }
  };

  const refreshHosts = async () => {
    try {
      const refreshed = await refresh();
      setRefreshError(refreshed ? "" : t("主机列表刷新失败。", "Could not refresh the host list."));
    } catch (error) {
      setRefreshError(errorText(error));
    }
  };

  const retryRefresh = async () => {
    if (!begin("refresh")) return;
    try {
      await refreshHosts();
    } finally {
      finish();
    }
  };

  const applyImport = async () => {
    if (!preview || !importIDs.length || !importPasswordValid || !begin("import")) return;
    setImportError("");
    setRefreshError("");
    try {
      const result = await desktopCall("ImportHostBundle", preview.path, password, preview.digest, importIDs, targetWorkspaceID);
      // Retire the import action before refreshing: a refresh failure must not invite a duplicate import.
      setImportResult(result);
      setPreview(null);
      setImportIDs([]);
      setPassword("");
      setPath("");
      setWorkspaceID(null);
      await refreshHosts();
    } catch (error) {
      setImportError(errorText(error));
    } finally {
      finish();
    }
  };

  const fileLimit = t("每个文件最多 1,000 台主机（含跳板机），上限 32 MiB。", "Up to 1,000 hosts including jump hosts, 32 MiB per file.");
  const picker = <Button ref={pickerRef} loading={pending === "pick"} onClick={() => void chooseFile()}>
    <Icon name="folderOpen" />{path ? t("更换文件…", "Change file…") : t("选择文件…", "Choose file…")}
  </Button>;

  return <>
    <Tabs.Content value="import" className="transfer-body ops-form host-transfer transfer-import" aria-busy={scopeBusy}>
      <fieldset className="import-sources" disabled={scopeBusy}>
        <legend>{t("导入来源", "Import from")}</legend>
        <label className="settings-option">
          <Icon name="lock" />
          <Icon name="check" className="option-check" />
          <Radio name="import-source" checked={source === "bundle"} onChange={() => setSource("bundle")} />
          <span>{t("WingSH 加密文件", "WingSH encrypted file")}</span>
          <small>{t("导入 .wingsh 中的主机和凭据", "Import hosts and credentials from a .wingsh file")}</small>
        </label>
        <label className="settings-option">
          <Icon name="terminal" />
          <Icon name="check" className="option-check" />
          <Radio name="import-source" checked={source === "ssh"} onChange={() => setSource("ssh")} />
          <span>{t("SSH 配置文件", "SSH config file")}</span>
          <small>{t("从 ~/.ssh/config 导入或同步主机", "Import or sync hosts from ~/.ssh/config")}</small>
        </label>
      </fieldset>
      {source === "ssh" ? children : <>
        <fieldset className="host-transfer-fields" disabled={busy}>
          <legend className="sr-only">{t("导入主机", "Import hosts")}</legend>
          {importResult ? <div className="transfer-result">
            <div role="status">
              <span className="transfer-check"><Icon name="check" /></span>
              <h3>{t("已导入 {count} 台主机", "Imported {count} hosts", { count: importResult.count })}</h3>
              <p className="footnote">{t("已保存到连接库，未自动连接。", "Saved to your connection library. No connections were opened.")}</p>
              {importResult.warnings?.map((warning, index) => <p className="transfer-warning" key={index}>{bundleText(warning, locale)}</p>)}
            </div>
            {refreshError && <div className="transfer-recovery" role="alert">
              <Icon name="info" />
              <div>{bundleErrorText(refreshError, locale)} {t("无需再次导入。", "No need to import again.")}</div>
              <Button loading={pending === "refresh"} onClick={() => void retryRefresh()}>
                <Icon name="refresh" />{t("刷新主机列表", "Refresh host list")}
              </Button>
            </div>}
            <Button variant="plain" onClick={resetImport}>{t("继续导入", "Import another file")}</Button>
          </div> : preview ? <div className="host-transfer-preview">
            <div className="transfer-row">
              <LinkButton onClick={resetImport}><Icon name="arrowLeft" />{t("修改文件或口令", "Edit file or passphrase")}</LinkButton>
              {picker}
            </div>
            <p className="footnote">{t("共 {count} 台主机。所需跳板机即使未勾选也会自动导入。", "{count} hosts. Required jump hosts are imported even if unchecked.", { count: preview.hosts?.length ?? 0 })}</p>
            <HostChoices hosts={preview.hosts ?? []} selected={importIDs} onChange={setImportIDs} label={t("选择导入主机", "Select hosts to import")} />
            <div className="transfer-destination">
              <FormField htmlFor={`${id}-workspace`} label={t("目标项目", "Target project")}>
                <Select id={`${id}-workspace`} value={targetWorkspaceID} onChange={event => setWorkspaceID(event.target.value)}>
                  <option value="">{t("不分配项目", "Unassigned")}</option>
                  {workspaces.map(workspace => <option key={workspace.id} value={workspace.id}>{workspace.name}</option>)}
                </Select>
              </FormField>
              <Button variant="primary" disabled={!importIDs.length} loading={pending === "import"} onClick={() => void applyImport()}>{t("导入所选 {count} 台主机", "Import {count} selected hosts", { count: importIDs.length })}</Button>
            </div>
          </div> : <div className="transfer-source">
            <div className="bundle-file">
              <div className="bundle-file-info" role="status">
                {path ? <>
                  <Icon name="file" />
                  <bdi title={path}>{path.split(/[\\/]/).pop()}</bdi>
                </> : <span>{t("主机文件 (.wingsh)", "Host file (.wingsh)")}</span>}
                <p className="footnote">{fileLimit}</p>
              </div>
              {picker}
              {path && <IconButton
                aria-label={t("移除所选文件", "Remove selected file")}
                title={t("移除所选文件", "Remove selected file")}
                onClick={() => { changeFile(""); pickerRef.current?.focus(); }}>
                <Icon name="close" />
              </IconButton>}
            </div>
            <FormField htmlFor={`${id}-password`} label={t("解密口令", "Decryption passphrase")}>
              <Input id={`${id}-password`} type="password" autoComplete="off" disabled={!path} aria-invalid={importPasswordTooLong} value={password} placeholder={t("输入导出时设置的口令", "Enter the passphrase used for export")} onChange={event => { setPassword(event.target.value); resetImport(); }} />
              {importPasswordTooLong && <p className="msg-warn">{passwordLimitMessage}</p>}
            </FormField>
            <div className="transfer-next">
              <p className="footnote"><Icon name="shield" />{t("预览时隐藏凭据。仅新增主机，不覆盖、不自动连接。", "Preview hides credentials. Import adds hosts without overwriting existing ones or connecting automatically.")}</p>
              <Button variant="primary" disabled={!path.trim() || !importPasswordValid} loading={pending === "preview"} onClick={() => void loadPreview()}>{t("解密并预览", "Decrypt & Preview")}</Button>
            </div>
          </div>}
          {importError && <p className="msg-error" role="alert">{bundleErrorText(importError, locale)}</p>}
        </fieldset>
        {busy && <p className="footnote" role="status">{t("处理中…", "Working…")}</p>}
      </>}
    </Tabs.Content>
    <Tabs.Content value="export" className="transfer-body ops-form host-transfer" aria-busy={busy}>
      <fieldset className="host-transfer-fields" disabled={busy}>
        <legend className="sr-only">{t("导出主机", "Export hosts")}</legend>
        {exportResult ? <div className="transfer-result">
          <div role="status">
            <span className="transfer-check"><Icon name="check" /></span>
            <h3>{t("已导出 {count} 台主机", "Exported {count} hosts", { count: exportResult.count })}</h3>
            <p className="mono footnote">{exportResult.path}</p>
            {exportResult.warnings?.map((warning, index) => <p className="transfer-warning" key={index}>{bundleText(warning, locale)}</p>)}
          </div>
          <Button variant="plain" onClick={resetExport}>{t("继续导出", "Export another file")}</Button>
        </div> : !hosts.length ? <p className="footnote">{t("暂无可导出的主机。", "No hosts to export.")}</p> : <div className="transfer-export">
          <div>
            <p className="transfer-security"><Icon name="lock" />{t("加密的 .wingsh 文件包含已保存的凭据和会话密码。", "Encrypted .wingsh files include saved credentials and session passwords.")}</p>
            <details>
              <summary>{t("导出范围与限制", "What's included and file limits")}</summary>
              <p className="footnote">{t("支持所有认证方式和 Git 服务，自动加入所需跳板机。SSH Agent 和 MFA 仍需在目标设备上配置或验证。", "All authentication methods and Git services are supported. Required jump hosts are added automatically. SSH Agent and MFA still require setup or verification on the target device.")} {fileLimit}</p>
            </details>
          </div>
          {exportable.length !== hosts.length && <p className="footnote">{t("当前文件格式不支持 ProxyCommand，已排除这些主机。", "ProxyCommand hosts are excluded because the bundle format does not support them.")}</p>}
          <HostChoices hosts={exportable} selected={selectedExportIDs} onChange={ids => { setExportIDs(ids); resetExport(); }} label={t("选择导出主机", "Select hosts to export")} />
          <div className="host-transfer-passwords">
            <label htmlFor={`${id}-export-password`}>{t("加密口令（至少 8 位）", "Passphrase (at least 8 characters)")}
              <Input id={`${id}-export-password`} type="password" autoComplete="new-password" minLength={8} aria-invalid={Boolean(exportPassword && !exportPasswordValid)} value={exportPassword} onChange={event => { setExportPassword(event.target.value); resetExport(); }} />
            </label>
            <label htmlFor={`${id}-confirmation`}>{t("确认口令", "Confirm passphrase")}
              <Input id={`${id}-confirmation`} type="password" autoComplete="new-password" value={confirmation} aria-invalid={Boolean(confirmation && confirmation !== exportPassword)} onChange={event => { setConfirmation(event.target.value); resetExport(); }} />
            </label>
          </div>
          <p className="footnote">{t("请妥善保管口令，忘记后无法恢复文件中的凭据。", "Keep the passphrase safe; credentials in the file cannot be recovered if it is lost.")}</p>
          {exportPassword && !exportPasswordValid && !exportPasswordTooLong && <p className="msg-warn">{t("口令至少 8 位，且不能全为空格。", "Use at least 8 characters, not only spaces.")}</p>}
          {exportPasswordTooLong && <p className="msg-warn">{passwordLimitMessage}</p>}
          {confirmation && confirmation !== exportPassword && <p className="msg-warn">{t("两次口令不一致。", "Passphrases do not match.")}</p>}
          {selectedExportIDs.length > 1000 && <p className="msg-warn">{t("所选主机超过 1000 台，请减少选择。", "More than 1000 hosts selected. Reduce the selection.")}</p>}
          <Button variant="primary" disabled={!selectedExportIDs.length || selectedExportIDs.length > 1000 || !exportPasswordValid || confirmation !== exportPassword} loading={pending === "export"} onClick={() => void exportBundle()}>{t("导出加密文件…", "Export encrypted file…")}</Button>
        </div>}
        {exportError && <p className="msg-error" role="alert">{bundleErrorText(exportError, locale)}</p>}
      </fieldset>
      {busy && <p className="footnote" role="status">{t("处理中…", "Working…")}</p>}
    </Tabs.Content>
  </>;
}
