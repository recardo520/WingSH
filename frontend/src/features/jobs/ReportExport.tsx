import { useEffect, useMemo, useRef, useState } from "react";
import { desktopCall, errorText, jobName, type Job } from "../../api";
import { translateBackendText, formatDateLocale, tr, useI18n } from "../../shared/i18n";
import { Modal } from "../../shared/ui/Modal";
import { useCoreDataStore } from "../../app/state/coreStore";

type ReportPage = { id: string; mode: string; text: string; next_after: number; has_more: boolean; truncated: boolean; redacted: boolean };

export function ReportExport({ jobs, workspaceID }: { jobs: Job[]; workspaceID: string }) {
  const { t, locale } = useI18n();
  const hosts = useCoreDataStore((s) => s.snapshot?.hosts);
  const deletedHosts = useCoreDataStore((s) => s.snapshot?.deleted_hosts);
  const hostNames = useMemo(
    () =>
      new Map([
        ...(hosts ?? []).map((h) => [h.id, h.name] as const),
        ...(deletedHosts ?? []).map(
          (h) =>
            [h.id, t("{name}（已删除）", "{name} (Deleted)", { name: h.name })] as const,
        ),
      ]),
    [hosts, deletedHosts, t],
  );
  const [open, setOpen] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [report, setReport] = useState<ReportPage | null>(null);
  const [preview, setPreview] = useState("");
  const [saved, setSaved] = useState("");
  const reportID = useRef("");
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; if (reportID.current) void desktopCall("ReportClose", reportID.current).catch(e => console.error(tr("关闭排障导出失败", "Failed to close diagnostics export"), e)); }; }, []);

  const close = async () => {
    if (busy) return;
    if (reportID.current) {
      try { await desktopCall("ReportClose", reportID.current); }
      catch (e) { setError(errorText(e)); return; }
    }
    reportID.current = ""; setOpen(false); setReport(null); setPreview(""); setError(""); setSaved("");
  };
  const generate = async () => {
    if (busy || selected.length === 0) return;
    setBusy(true); setError(""); setSaved("");
    try {
      if (reportID.current) await desktopCall("ReportClose", reportID.current);
      reportID.current = ""; setReport(null); setPreview("");
      const page = await desktopCall("ReportStart", { job_ids: selected, workspace_id: workspaceID });
      if (!alive.current) { await desktopCall("ReportClose", page.id); return; }
      reportID.current = page.id;
      setReport(page); setPreview(page.text);
    } catch (e) { if (alive.current) setError(errorText(e)); }
    finally { if (alive.current) setBusy(false); }
  };
  const editSelection = async () => {
    if (busy) return;
    setBusy(true); setError("");
    try { if (reportID.current) await desktopCall("ReportClose", reportID.current); reportID.current="";setReport(null);setPreview("");setSaved(""); }
    catch(e) { setError(errorText(e)); }
    finally { setBusy(false); }
  };
  const save = async () => {
    if (!report || busy) return;
    setBusy(true); setError("");
    try { const name = await desktopCall("SaveReport", report.id); if (alive.current && name) setSaved(name); }
    catch (e) { if (alive.current) setError(errorText(e)); }
    finally { if (alive.current) setBusy(false); }
  };
  return <>
    <button className="btn sm" type="button" disabled={jobs.length === 0} onClick={() => { setSelected([]); setOpen(true); }}>{t("导出脱敏排障包", "Export redacted bundle")}</button>
    {open && <Modal title={t("导出脱敏排障包", "Export redacted diagnostics bundle")} size="lg" busy={busy} close={() => void close()}>
      <div className="dialog-body">
        <p className="muted">{t("选择当前已加载的任务（最多 20 个），导出内容会自动脱敏（开启本地模型时需模型就绪）。", "Select up to 20 loaded jobs. Exported content is automatically redacted (local model must be ready if enabled).")}</p>
        {!report && <div className="inline-actions"><button type="button" className="btn sm" disabled={busy} onClick={() => setSelected(jobs.slice(0,20).map(j => j.job_id))}>{t("选择前 {count} 项", "Select first {count}", { count: Math.min(20, jobs.length) })}</button><button type="button" className="btn sm" disabled={busy || !selected.length} onClick={() => setSelected([])}>{t("清空选择", "Clear selection")}</button></div>}
        <div role="group" className="ops-selection" aria-label={t("选择导出任务", "Select jobs to export")}>
          {jobs.map(job => {
            const hostLabel = hostNames.get(job.host_id);
            const timeLabel = job.created_at
              ? new Date(job.created_at).toLocaleString(formatDateLocale(locale), {
                  month: "2-digit",
                  day: "2-digit",
                  hour: "2-digit",
                  minute: "2-digit",
                  hour12: false,
                })
              : "";
            return (
              <label key={job.job_id}>
                <input type="checkbox" checked={selected.includes(job.job_id)} disabled={busy || !!report || selected.length >= 20 && !selected.includes(job.job_id)} onChange={e => setSelected(prev => e.target.checked ? [...prev, job.job_id] : prev.filter(id => id !== job.job_id))} />
                {jobName(job)}
                {hostLabel ? ` · ${hostLabel}` : ""}
                {timeLabel ? ` · ${timeLabel}` : ""}
              </label>
            );
          })}
        </div>
        {report && <>
          <p role="status">
            {t("脱敏模式：{mode}。", "Redaction mode: {mode}.", {
              mode:
                report.mode === "rules+model"
                  ? t("规则 + 本地模型", "Rules + Local model")
                  : report.mode === "rules"
                    ? t("内置规则", "Built-in rules")
                    : report.mode,
            })}
            {report.truncated && t("排障包已按容量限制截断。", " Bundle truncated due to size limit.")}
            {report.has_more && t("此处仅预览前段，保存时写入完整内容。", " Showing preview only; full content is written on save.")}
          </p>
          <textarea className="native-input" aria-label={t("排障包脱敏预览", "Redacted bundle preview")} readOnly rows={15} value={preview} />
        </>}
        {saved && <p role="status">{t("已保存：{path}", "Saved: {path}", { path: saved })}</p>}
        {error && <p className="msg-error" role="alert">{translateBackendText(error, locale)}</p>}
      </div>
      <div className="dialog-foot">
        <button type="button" className="btn" disabled={busy} onClick={() => void close()}>{t("关闭", "Close")}</button>
        {report && <button type="button" className="btn" disabled={busy} onClick={() => void editSelection()}>{t("返回修改选择", "Edit selection")}</button>}
        {!report ? <button type="button" className="btn primary" disabled={busy || selected.length === 0} onClick={() => void generate()}>{busy ? t("脱敏处理中…", "Redacting...") : t("生成并预览", "Generate preview")}</button> : <button type="button" className="btn primary" disabled={busy} onClick={() => void save()}>{busy ? t("保存中…", "Saving...") : t("保存 Markdown…", "Save Markdown...")}</button>}
      </div>
    </Modal>}
  </>;
}
