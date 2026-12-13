import { useEffect, useState } from "react";
import { desktopCall, errorText } from "../../api";
import { translateBackendText, useI18n } from "../../shared/i18n";
import { useCoreActions } from "../../app/state/coreStore";
import { useDirtyGuard } from "../../app/state/stores/dirtyGuardStore";

import type { core_SSHImportPreview } from "../../api/desktopContract";

function adaptPreview(data: core_SSHImportPreview) {
  return { ...data, candidates: (data.candidates ?? []).map((item) => ({ ...item, warnings: item.warnings ?? [] })) };
}
type Preview = ReturnType<typeof adaptPreview>;

export function SSHImport({ guardScope = "settings" }: { guardScope?: string } = {}) {
  const { t, locale } = useI18n();
  const { refresh } = useCoreActions();
  const [path, setPath] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ alias: string; host_id?: string; error?: string }[]>([]);
  useDirtyGuard("ssh-import", guardScope, {
    dirty: Boolean(path || selected.length),
    busy,
  });

  const load = async (targetPath = path) => {
    if (busy) return;
    setBusy(true);
    setError("");
    setPreview(null);
    setSelected([]);
    setResult([]);
    try {
      setPreview(adaptPreview(await desktopCall("SSHImportPreview", targetPath)));
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    let alive = true;
    setBusy(true);
    void desktopCall("SSHImportPreview", "")
      .then((res) => {
        if (alive) setPreview(adaptPreview(res));
      })
      .catch((err) => {
        if (alive) setError(errorText(err));
      })
      .finally(() => {
        if (alive) setBusy(false);
      });
    return () => {
      alive = false;
    };
  }, []);

  const apply = async () => {
    if (!preview || busy) return;
    setBusy(true);
    setError("");
    try {
      setResult(await desktopCall("SSHImportApply", preview.path, preview.digest, selected) ?? []);
      await refresh();
      setSelected([]);
      setPath("");
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  const selectableAliases = (preview?.candidates ?? [])
    .filter((c) => c.supported && !c.conflict)
    .map((c) => c.alias);
  const allSelected =
    selectableAliases.length > 0 &&
    selectableAliases.every((alias) => selected.includes(alias));

  return <div className="inset-group ops-form"><div className="inset-block">
    <h3>{t("SSH 配置导入与手动同步", "SSH Config Import & Manual Sync")}</h3>
    <p className="footnote">{t("读取本机 SSH 配置文件并预览可导入的主机，仅新增或更新勾选的条目；无法自动映射的高级项会逐项标注。", "Reads your local SSH config file and previews importable hosts. Only checked entries are added or updated; unsupported directives are flagged individually.")}</p>
    <div className="field">
      <label htmlFor="ssh-import-path">{t("配置路径", "Config path")}</label>
      <div className="input-with-btn">
        <input id="ssh-import-path" className="native-input" value={path} disabled={busy} onChange={e => { setPath(e.target.value); setPreview(null); }} placeholder={t("留空使用 ~/.ssh/config", "Leave blank for ~/.ssh/config")} />
        <button type="button" className="btn sm" disabled={busy} onClick={() => void load()}>{busy ? t("处理中…", "Loading…") : t("读取并预览", "Load & Preview")}</button>
      </div>
    </div>
    {preview && <>
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "8px", flexWrap: "wrap" }}>
        <p className="mono footnote" style={{ margin: 0 }}>{preview.path}</p>
        {selectableAliases.length > 1 && (
          <button
            type="button"
            className="link-btn subtle"
            disabled={busy}
            onClick={() => setSelected(allSelected ? [] : selectableAliases)}
          >
            {allSelected ? t("取消全选", "Clear selection") : t("全选可用 ({count})", "Select all ({count})", { count: selectableAliases.length })}
          </button>
        )}
      </div>
      {preview.warnings?.map((warning, index) => <p className="msg-warn" key={index} role="status">{translateBackendText(warning, locale)}</p>)}
      {!preview.candidates.length && <p className="footnote">{t("未找到可导入的具体主机（通配项仅作为默认参数）。", "No concrete hosts found to import (wildcard blocks apply only as defaults).")}</p>}
      {preview.candidates.map(candidate => <div className="inset-block" key={candidate.alias}>
        <label>
          <input type="checkbox" disabled={busy || !candidate.supported || Boolean(candidate.conflict)} checked={selected.includes(candidate.alias)} onChange={e => setSelected(values => e.target.checked ? [...values, candidate.alias] : values.filter(value => value !== candidate.alias))} />
          <strong>{candidate.alias}</strong> · {candidate.existing_id ? t("同步已导入主机", "Update imported host") : t("新建主机", "New host")}
        </label>
        <p className="mono footnote">{candidate.user}@{candidate.address}:{candidate.port}{candidate.jump ? t(" 经 {jump}", " via {jump}", { jump: candidate.jump }) : ""}</p>
        {candidate.conflict && <p className="msg-error">{translateBackendText(candidate.conflict, locale)}</p>}
        {candidate.warnings.map((warning, index) => <p className="footnote" key={index}>{translateBackendText(warning, locale)}</p>)}
      </div>)}
      <button type="button" className="btn primary" disabled={busy || !selected.length} onClick={() => void apply()}>{t("导入 / 同步所选 {count} 台主机", "Import / Sync {count} Selected", { count: selected.length })}</button>
    </>}
    {result.map(item => <p key={item.alias} className={item.error ? "msg-error" : "msg-notice"}>{item.alias}{t("：", ": ")}{item.error ? translateBackendText(item.error, locale) : t("已保存；首次连接仍需核验指纹", "Saved; fingerprint verification is still required on first connection")}</p>)}
    {error && <p className="msg-error" role="alert">{translateBackendText(error, locale)}</p>}
  </div></div>;
}
