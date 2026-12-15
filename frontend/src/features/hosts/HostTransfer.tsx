import { useId, useRef, useState } from "react";
import { authMethodLabel, desktopCall, errorText } from "../../api";
import type { DesktopMethods } from "../../api/desktopContract";
import { useCoreActions, useCoreDataStore, usePreferencesStore } from "../../app/state/coreStore";
import { useDirtyGuard } from "../../app/state/stores/dirtyGuardStore";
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
  return <>
    <button type="button" className="link-btn subtle" disabled={!hosts.length} onClick={() => onChange(allSelected ? [] : hosts.map(host => host.id))}>
      {allSelected ? t("取消全选", "Clear selection") : t("全选", "Select all")}
      {t("（已选 {count}）", " ({count} selected)", { count: selected.length })}
    </button>
    <div className="host-transfer-choices" role="group" aria-label={label}>
      {hosts.map(host => {
        const method = host.auth_method;
        const auth = method === undefined || method === "" || method === "password" || method === "private_key" || method === "agent" || method === "keyboard_interactive"
          ? authMethodLabel(method) : method;
        const jump = host.jump_host_id && hosts.find(item => item.id === host.jump_host_id);
        return <div className="host-transfer-choice" key={host.id}>
          <label>
            <input type="checkbox" checked={selected.includes(host.id)} onChange={event => onChange(event.target.checked ? [...selected, host.id] : selected.filter(id => id !== host.id))} />
            <span><strong>{host.name}</strong><span className="mono footnote">{host.user}@{host.address}:{host.port}</span></span>
          </label>
          <p className="footnote">{auth}{host.jump_host_id ? t(" · 经 {jump}", " · via {jump}", { jump: jump ? jump.name : host.jump_host_id }) : ""}</p>
          {host.warnings?.map((warning, index) => <p className="msg-warn" key={index}>{bundleText(warning, locale)}</p>)}
        </div>;
      })}
    </div>
  </>;
}

export function HostTransfer({ guardScope = "settings" }: { guardScope?: string } = {}) {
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
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const selectedExportIDs = exportIDs.filter(hostID => hosts.some(host => host.id === hostID));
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
  const begin = () => {
    if (busyRef.current) return false;
    busyRef.current = true;
    setBusy(true);
    return true;
  };
  const finish = () => {
    busyRef.current = false;
    setBusy(false);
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
    if (!selectedExportIDs.length || selectedExportIDs.length > 1000 || !exportPasswordValid || confirmation !== exportPassword || !begin()) return;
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

  const chooseFile = async () => {
    if (!begin()) return;
    try {
      const chosen = await desktopCall("PickSSHFile", "host_bundle", path);
      if (!chosen) return;
      setPath(chosen);
      resetImport();
    } catch (error) {
      setImportError(errorText(error));
    } finally {
      finish();
    }
  };

  const loadPreview = async () => {
    if (!path.trim() || !importPasswordValid || !begin()) return;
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

  const applyImport = async () => {
    if (!preview || !importIDs.length || !importPasswordValid || !begin()) return;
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
      try {
        if (!await refresh()) {
          setRefreshError(t("主机列表刷新失败。", "Could not refresh the host list."));
        }
      } catch (error) {
        setRefreshError(errorText(error));
      }
    } catch (error) {
      setImportError(errorText(error));
    } finally {
      finish();
    }
  };

  return <section className="inset-group ops-form host-transfer" aria-labelledby={`${id}-title`} aria-busy={busy}>
    <div className="inset-block">
      <h3 id={`${id}-title`}>{t("加密主机导入与导出", "Encrypted Host Import & Export")}</h3>
      <p className="footnote">{t("单个加密 .wingsh 文件，包含已保存的凭据和会话密码。SSH Agent 和 MFA 仍需在目标设备上配置或验证。", "One encrypted .wingsh file includes saved credentials and session passwords. SSH Agent and MFA still require setup or verification on the target device.")}</p>
      <p className="footnote">{t("每个文件最多 1000 台主机、32 MiB（含自动加入的跳板机）。", "Each file supports up to 1000 hosts and 32 MiB, including automatically added jump hosts.")}</p>
      <fieldset className="host-transfer-fields" disabled={busy}>
        <legend className="sr-only">{t("加密主机传输", "Encrypted host transfer")}</legend>
        <section aria-labelledby={`${id}-export`}>
          <h4 id={`${id}-export`}>{t("导出主机", "Export hosts")}</h4>
          <p className="footnote">{t("可选所有认证方式的主机，包括 Git 服务。所需跳板机会自动加入文件，最终数量可能更多。", "Select hosts with any authentication method, including Git services. Required jump hosts are added automatically; the final count may be higher.")}</p>
          {!hosts.length && <p className="footnote">{t("暂无可导出的主机。", "No hosts to export.")}</p>}
          <HostChoices hosts={hosts} selected={selectedExportIDs} onChange={ids => { setExportIDs(ids); resetExport(); }} label={t("选择导出主机", "Select hosts to export")} />
          <div className="host-transfer-passwords">
            <label htmlFor={`${id}-export-password`}>{t("加密口令（至少 8 位）", "Passphrase (at least 8 characters)")}
              <input id={`${id}-export-password`} className="native-input" type="password" autoComplete="new-password" minLength={8} aria-invalid={Boolean(exportPassword && !exportPasswordValid)} value={exportPassword} onChange={event => { setExportPassword(event.target.value); resetExport(); }} />
            </label>
            <label htmlFor={`${id}-confirmation`}>{t("确认口令", "Confirm passphrase")}
              <input id={`${id}-confirmation`} className="native-input" type="password" autoComplete="new-password" value={confirmation} aria-invalid={Boolean(confirmation && confirmation !== exportPassword)} onChange={event => { setConfirmation(event.target.value); resetExport(); }} />
            </label>
          </div>
          <p className="footnote">{t("请妥善保管口令；忘记后无法恢复文件中的凭据。", "Keep the passphrase safe; credentials in the file cannot be recovered if it is lost.")}</p>
          {exportPassword && !exportPasswordValid && !exportPasswordTooLong && <p className="msg-warn">{t("口令至少 8 位，且不能全为空格。", "Use at least 8 characters, not only spaces.")}</p>}
          {exportPasswordTooLong && <p className="msg-warn">{passwordLimitMessage}</p>}
          {confirmation && confirmation !== exportPassword && <p className="msg-warn">{t("两次口令不一致。", "Passphrases do not match.")}</p>}
          {selectedExportIDs.length > 1000 && <p className="msg-warn">{t("所选主机超过 1000 台，请减少选择。", "More than 1000 hosts selected. Reduce the selection.")}</p>}
          <button type="button" className="btn" disabled={!selectedExportIDs.length || selectedExportIDs.length > 1000 || !exportPasswordValid || confirmation !== exportPassword} onClick={() => void exportBundle()}>{t("导出加密文件…", "Export encrypted file…")}</button>
          {exportResult && <div role="status">
            <p className="msg-notice">{t("已导出 {count} 台主机。", "Exported {count} hosts.", { count: exportResult.count })}</p>
            <p className="mono footnote">{exportResult.path}</p>
            {exportResult.warnings?.map((warning, index) => <p className="msg-warn" key={index}>{bundleText(warning, locale)}</p>)}
          </div>}
          {exportError && <p className="msg-error" role="alert">{bundleErrorText(exportError, locale)}</p>}
        </section>
        <section aria-labelledby={`${id}-import`}>
          <h4 id={`${id}-import`}>{t("导入主机", "Import hosts")}</h4>
          <p className="footnote">{t("选择 .wingsh 文件并输入口令，再点击预览。预览不显示秘密；导入只新增主机，不覆盖现有主机，也不会自动连接。", "Choose a .wingsh file, enter its passphrase, then preview. Previews show no secrets. Import creates new hosts without overwriting existing hosts or connecting automatically.")}</p>
          <div className="field">
            <label htmlFor={`${id}-path`}>{t("加密文件路径", "Encrypted file path")}</label>
            <div className="input-with-btn">
              <input id={`${id}-path`} className="native-input" value={path} placeholder=".wingsh" onChange={event => { setPath(event.target.value); resetImport(); }} />
              <button type="button" className="btn sm" onClick={() => void chooseFile()}>{t("选择 .wingsh…", "Choose .wingsh…")}</button>
            </div>
          </div>
          <label htmlFor={`${id}-password`}>{t("解密口令", "Decryption passphrase")}
            <input id={`${id}-password`} className="native-input" type="password" autoComplete="off" aria-invalid={importPasswordTooLong} value={password} onChange={event => { setPassword(event.target.value); resetImport(); }} />
          </label>
          {importPasswordTooLong && <p className="msg-warn">{passwordLimitMessage}</p>}
          <button type="button" className="btn" disabled={!path.trim() || !importPasswordValid} onClick={() => void loadPreview()}>{t("解密并预览", "Decrypt & Preview")}</button>
          {preview && <div className="host-transfer-preview">
            <p className="footnote">{t("预览：{count} 台主机。所需跳板机将自动导入，即使未勾选；最终数量可能更多。", "Preview: {count} hosts. Required jump hosts are imported even if unchecked; the final count may be higher.", { count: preview.hosts?.length ?? 0 })}</p>
            <HostChoices hosts={preview.hosts ?? []} selected={importIDs} onChange={setImportIDs} label={t("选择导入主机", "Select hosts to import")} />
            <div className="field">
              <label htmlFor={`${id}-workspace`}>{t("目标项目", "Target project")}</label>
              <select id={`${id}-workspace`} className="native-input" value={targetWorkspaceID} onChange={event => setWorkspaceID(event.target.value)}>
                <option value="">{t("不分配项目", "Unassigned")}</option>
                {workspaces.map(workspace => <option key={workspace.id} value={workspace.id}>{workspace.name}</option>)}
              </select>
            </div>
            <button type="button" className="btn primary" disabled={!importIDs.length} onClick={() => void applyImport()}>{t("导入所选 {count} 台主机", "Import {count} selected hosts", { count: importIDs.length })}</button>
          </div>}
          {importResult && <div role="status">
            <p className="msg-notice">{t("已导入 {count} 台新主机，未自动连接。", "Imported {count} new hosts. No connections were opened.", { count: importResult.count })}</p>
            {importResult.warnings?.map((warning, index) => <p className="msg-warn" key={index}>{bundleText(warning, locale)}</p>)}
          </div>}
          {refreshError && <p className="msg-warn" role="alert">{t("导入已成功，但列表刷新失败。请刷新状态，不要重复导入。", "Import succeeded, but the list could not refresh. Refresh the app state; do not import again.")} {bundleErrorText(refreshError, locale)}</p>}
          {importError && <p className="msg-error" role="alert">{bundleErrorText(importError, locale)}</p>}
        </section>
      </fieldset>
      {busy && <p className="footnote" role="status">{t("处理中…", "Working…")}</p>}
    </div>
  </section>;
}
