import { useEffect, useMemo, useRef, useState } from "react";
import { desktopCall, errorText, jobName, type Job } from "../../api";
import { translateBackendText, formatDateLocale, tr, useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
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
      <div className="dialog-body report-body">
        {!report ? <>
          <div className="report-heading">
            <strong>{t("选择导出任务", "Select jobs to export")}</strong>
            <span className="muted num" role="status">{t("已选 {count} / 20", "{count} / 20 selected", { count: selected.length })}</span>
            <div className="inline-actions">
              <button type="button" className="link-btn" disabled={busy} onClick={() => setSelected(jobs.slice(0, 20).map(j => j.job_id))}>{t("选择前 {count} 项", "Select first {count}", { count: Math.min(20, jobs.length) })}</button>
              <button type="button" className="link-btn subtle" disabled={busy || !selected.length} onClick={() => setSelected([])}>{t("清空选择", "Clear selection")}</button>
            </div>
          </div>
          <div role="group" className="report-jobs" aria-label={t("选择导出任务", "Select jobs to export")}>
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
                  <input type="checkbox" checked={selected.includes(job.job_id)} disabled={busy || selected.length >= 20 && !selected.includes(job.job_id)} onChange={e => setSelected(prev => e.target.checked ? [...prev, job.job_id] : prev.filter(id => id !== job.job_id))} />
                  <span>{jobName(job)}</span>
                  <span className="muted">{hostLabel}</span>
                  <span className="num muted">{timeLabel}</span>
                </label>
              );
            })}
          </div>
          <p className="footnote">{t("仅显示已加载的任务。导出会自动脱敏，启用本地模型时需等待模型就绪。", "Only loaded jobs are shown. Export is automatically redacted and requires the local model to be ready if enabled.")}</p>
        </> : <>
          <div className="report-heading">
            <strong>{t("脱敏预览 · {count} 个任务", "Redacted preview · Jobs: {count}", { count: selected.length })}</strong>
            <span className="muted">
              {t("脱敏模式：{mode}", "Redaction mode: {mode}", {
                mode: report.mode === "rules+model" ? t("规则 + 本地模型", "Rules + Local model")
                  : report.mode === "rules" ? t("内置规则", "Built-in rules") : report.mode,
              })}
            </span>
          </div>
          {report.truncated && <p className="msg-warn" role="status">{t("排障包已按容量限制截断。", "Bundle truncated due to size limit.")}</p>}
          <textarea className="native-input mono" aria-label={t("排障包脱敏预览", "Redacted bundle preview")} readOnly value={preview} />
          {report.has_more && <p className="footnote">{t("这里只显示开头部分，保存时会写入排障包的全部可用内容。", "Only the beginning is shown. Saving includes all available bundle content.")}</p>}
          {saved && <div className="report-saved" role="status"><Icon name="check" /><span>{t("已保存：{path}", "Saved: {path}", { path: saved })}</span></div>}
        </>}
        {error && <p className="msg-error" role="alert">{translateBackendText(error, locale)}</p>}
      </div>
      <div className="dialog-foot report-foot">
        <button type="button" className="btn" disabled={busy} onClick={() => void close()}>{t("关闭", "Close")}</button>
        {report && <button type="button" className="btn plain" disabled={busy} onClick={() => void editSelection()}>{t("返回修改选择", "Edit selection")}</button>}
        {!report ? <button type="button" className="btn primary" disabled={busy || selected.length === 0} onClick={() => void generate()}>{busy ? t("脱敏处理中…", "Redacting...") : t("生成并预览", "Generate preview")}</button> : <button type="button" className={saved ? "btn" : "btn primary"} disabled={busy} onClick={() => void save()}>{busy ? t("保存中…", "Saving...") : saved ? t("另存为…", "Save as…") : t("保存 Markdown…", "Save Markdown...")}</button>}
      </div>
    </Modal>}
  </>;
}
