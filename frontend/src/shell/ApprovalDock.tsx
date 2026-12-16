import { useEffect, useMemo, useRef, useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import {
  desktopCall,
  errorText,
  formatAICaller,
  isMac,
  jobName,
  type Detail,
} from "../api";
import { FileDiff } from "../features/files/FileDiff";
import { EnvironmentList, RiskList, ScriptCode } from "../features/jobs/ScriptCode";
import { hasOpenModal } from "../shared/ui/Modal";
import { Icon } from "../shared/ui/Icon";
import { tr, useI18n, message } from "../shared/i18n";
import {
  useActiveWorkspace,
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
} from "../app/state/coreStore";
import { useNavigationStore } from "../app/state/tabsStore";

function formatRemaining(expiresAt?: string, nowMs = Date.now()) {
  if (!expiresAt) return "";
  const target = Date.parse(expiresAt);
  if (Number.isNaN(target) || target <= 0) return "";
  const sec = Math.max(0, Math.ceil((target - nowMs) / 1000));
  if (sec === 0) return tr("即将过期", "Expiring");
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  const clock = `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
  return tr("剩余 {clock}", "{clock} left", { clock });
}

export function ApprovalDock({ preferredJobId }: { preferredJobId?: string }) {
  const { t, isEn } = useI18n();
  const pendingApprovals = useCoreDataStore((s) => s.snapshot?.pending_approvals);
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const activeWorkspace = useActiveWorkspace();
  const { action } = useCoreActions();
  const busyKeys = useFeedbackStore((s) => s.busyKeys);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const isBusy = (key: string) => busyKeys.has(key);
  const setDockMode = useNavigationStore((s) => s.setDockMode);
  const approvalsWide = useNavigationStore((s) => s.approvalsWide);
  const setApprovalsWide = useNavigationStore((s) => s.setApprovalsWide);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);

  const pending = pendingApprovals ?? [];
  const [selectedJobId, setSelectedJobId] = useState(preferredJobId ?? "");
  const [loadedDetail, setDetail] = useState<Detail | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadErr, setLoadErr] = useState("");
  const [shownEnv, setShownEnv] = useState<Set<string>>(() => new Set());
  const [reviewedDigest, setReviewedDigest] = useState("");
  const [nowMs, setNowMs] = useState(() => Date.now());

  useEffect(() => {
    if (preferredJobId) setSelectedJobId(preferredJobId);
  }, [preferredJobId]);

  const currentJob = useMemo(() => {
    if (!pending.length) return undefined;
    return pending.find((j) => j.job_id === selectedJobId) ?? pending[0];
  }, [pending, selectedJobId]);

  // Only expose detail when it strictly matches the currently selected job ID.
  const detail =
    currentJob && loadedDetail?.job.job_id === currentJob.job_id
      ? loadedDetail
      : null;

  const currentIndex = currentJob
    ? pending.findIndex((j) => j.job_id === currentJob.job_id)
    : -1;

  useEffect(() => {
    setDetail(null);
    setReviewedDigest("");
    setLoadErr("");
    setShownEnv(new Set());
    if (!currentJob) {
      setLoading(false);
      return;
    }
    let alive = true;
    const targetJobId = currentJob.job_id;
    setLoading(true);
    void desktopCall("Details", targetJobId)
      .then((d) => {
        if (alive && d.job.job_id === targetJobId) setDetail(d);
      })
      .catch((e) => {
        if (alive) setLoadErr(errorText(e));
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [currentJob?.job_id, currentJob?.execution_digest]);

  const digestReady = Boolean(
    currentJob &&
      detail &&
      !loading &&
      detail.job.job_id === currentJob.job_id &&
      (!currentJob.execution_digest ||
        detail.job.execution_digest === currentJob.execution_digest),
  );

  useEffect(() => {
    if (!currentJob?.approval_expires_at) return;
    setNowMs(Date.now());
    const timer = setInterval(() => setNowMs(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [currentJob?.approval_expires_at]);

  const targetHost = currentJob ? hostMap.get(currentJob.host_id) : undefined;
  const requiresExplicitReview = Boolean(
    targetHost?.production ||
      detail?.risks?.some((r) => r.level === "high"),
  );
  const reviewSatisfied =
    !requiresExplicitReview ||
    (digestReady &&
      Boolean(detail) &&
      reviewedDigest === `${currentJob?.job_id}:${detail?.job.execution_digest}`);

  const decide = (allow: boolean) => {
    if (
      !currentJob ||
      !detail ||
      loading ||
      detail.job.job_id !== currentJob.job_id ||
      isBusy(`job:${currentJob.job_id}`) ||
      (allow && !reviewSatisfied)
    ) {
      return;
    }
    const jid = currentJob.job_id;
    const digest = detail.job.execution_digest;
    const title = `${targetHost?.name ?? currentJob.host_id} · ${jobName(currentJob)}`;
    setReviewedDigest("");
    void action(`job:${jid}`, async () => {
      await desktopCall("Approve", jid, digest, allow);
      pushToast(
        allow
          ? message("已批准：{title}", "Approved: {title}", { title })
          : message("已拒绝：{title}", "Rejected: {title}", { title }),
        allow ? "ok" : "warn",
      );
    });
  };

  // Keep the listener stable while countdowns update the rest of the dock.
  const shortcutRef = useRef({ decide, currentJob, detail, loading });
  shortcutRef.current = { decide, currentJob, detail, loading };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (
        e.repeat ||
        e.isComposing ||
        e.keyCode === 229 ||
        e.defaultPrevented ||
        hasOpenModal()
      ) {
        return;
      }
      const target = e.target as HTMLElement | null;
      if (
        target?.closest(".xterm") ||
        (target?.tagName === "INPUT" &&
          (target as HTMLInputElement).type !== "checkbox") ||
        target?.tagName === "TEXTAREA" ||
        target?.isContentEditable
      ) {
        return;
      }
      const current = shortcutRef.current;
      if (!current.currentJob || !current.detail || current.loading) return;
      if (
        (e.metaKey || e.ctrlKey) &&
        !e.altKey &&
        (e.key === "Enter" || e.key === "Backspace")
      ) {
        e.preventDefault();
        current.decide(e.key === "Enter");
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  if (!pending.length) {
    return (
      <>
        <div className="dock-head">
          <span className="dock-title">{t("AI 审批", "AI Approvals")}</span>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("关闭审批面板", "Close approvals panel")}
            onClick={() => setDockMode(null)}
          >
            <Icon name="close" />
          </button>
        </div>
        <div className="empty-state">
          <span className="empty-icon">
            <Icon name="approval" />
          </span>
          <h2>{t("暂无待审批命令", "No pending approvals")}</h2>
          <p>
            {t(
              "AI 申请执行命令时会在此侧栏提醒，可与当前终端并行审阅与批准。",
              "AI execution requests appear here so you can review and approve them alongside your terminal.",
            )}
          </p>
        </div>
      </>
    );
  }

  const jumpHost = targetHost?.jump_host_id
    ? hostMap.get(targetHost.jump_host_id)
    : undefined;
  const remaining = formatRemaining(currentJob?.approval_expires_at, nowMs);
  const busy = currentJob ? isBusy(`job:${currentJob.job_id}`) : false;

  return (
    <>
      <div className="dock-head">
        <span className="dock-title">
          {t("AI 审批", "AI Approvals")}{" "}
          <span className="num muted" style={{ fontWeight: 400 }}>
            {currentIndex + 1}/{pending.length}
          </span>
        </span>
        <div style={{ display: "flex", gap: "2px" }}>
          <button
            type="button"
            className="tb-icon"
            aria-label={approvalsWide ? t("还原抽屉宽度", "Restore drawer width") : t("展宽审阅长脚本", "Widen drawer for long scripts")}
            title={approvalsWide ? t("还原抽屉宽度", "Restore drawer width") : t("展宽审阅长脚本", "Widen drawer for long scripts")}
            onClick={() => setApprovalsWide(!approvalsWide)}
          >
            <Icon name="expand" />
          </button>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("收起审批面板", "Collapse approvals panel")}
            title={t("收起 (Esc)", "Collapse (Esc)")}
            onClick={() => setDockMode(null)}
          >
            <Icon name="close" />
          </button>
        </div>
      </div>

      {pending.length > 1 && (
        <div className="appr-queue" role="tablist" aria-label={t("待审批队列", "Pending approvals queue")}>
          {pending.map((j) => {
            const h = hostMap.get(j.host_id);
            const active = j.job_id === currentJob?.job_id;
            return (
              <button
                key={j.job_id}
                type="button"
                role="tab"
                aria-selected={active}
                className={`appr-qtab ${active ? "active" : ""}`}
                title={[jobName(j), h?.name ?? j.host_id, j.file_apply?.path].filter(Boolean).join(" · ")}
                onClick={() => setSelectedJobId(j.job_id)}
              >
                {h?.production && <span className="prod-dot" />}
                <span className="appr-qtab-text">
                  <span className="appr-qtab-name">{jobName(j)}</span>
                  <span className="appr-qtab-host">{h?.name ?? j.host_id}</span>
                </span>
              </button>
            );
          })}
        </div>
      )}

      <div className="dock-scroll">
        {currentJob && (
          <div className="appr-meta">
            <div
              style={{
                display: "flex",
                justifyContent: "space-between",
                alignItems: "baseline",
                gap: "8px",
              }}
            >
              <span className="appr-title">{jobName(currentJob)}</span>
              {remaining && (
                <span
                  className="mono num"
                  style={{ fontSize: "11.5px", color: "var(--warn)", flex: "none" }}
                >
                  {remaining}
                </span>
              )}
            </div>
            <div className="appr-sub">
              <span style={{ color: "var(--ink)" }}>
                {jumpHost ? `${jumpHost.name} → ` : ""}
                {targetHost?.name ?? currentJob.host_id}
              </span>
              {targetHost?.production && (
                <span style={{ color: "var(--danger)", fontWeight: 600 }}>
                  {t("生产", "Prod")}
                </span>
              )}
              {activeWorkspace &&
                !activeWorkspace.host_ids.includes(currentJob.host_id) && (
                  <span style={{ color: "var(--warn)", fontSize: "11px" }}>
                    {t("其他项目", "Other workspace")}
                  </span>
                )}
              <span className="muted">·</span>
              <span>{formatAICaller(currentJob.caller)}</span>
              {detail?.restored_aliases ? (
                <>
                  <span className="muted">·</span>
                  <span style={{ color: "var(--live)" }}>
                    {t("已还原 {n} 处代号", "Restored {n} aliases", { n: detail.restored_aliases })}
                    {detail.source_host_ids?.length
                      ? t("（来源：{hosts}）", " (from: {hosts})", {
                          hosts: detail.source_host_ids
                            .map((id) => hostMap.get(id)?.name ?? id)
                            .join(isEn ? ", " : "、"),
                        })
                      : ""}
                  </span>
                </>
              ) : null}
            </div>
            <div
              style={{
                display: "flex",
                justifyContent: "space-between",
                alignItems: "center",
                gap: "8px",
                flexWrap: "wrap",
              }}
            >
              {!currentJob.file_apply && (
                <code
                  className="mono"
                  style={{ fontSize: "11px", color: "var(--ink-3)" }}
                >
                  {detail?.execution.interpreter || t("读取中…", "Loading…")} ·{" "}
                  {detail?.execution.cwd || "—"} ·{" "}
                  {t("限时 {timeout}", "Timeout {timeout}", {
                    timeout: detail?.execution.run_timeout_ms
                      ? `${detail.execution.run_timeout_ms / 1000}s`
                      : "—",
                  })}
                  {t(" · 非交互执行", " · Non-interactive")}
                </code>
              )}
              <button
                type="button"
                className="link-btn subtle"
                style={{ fontSize: "11.5px" }}
                onClick={() => openHostTasks(currentJob.host_id, currentJob.job_id)}
              >
                {t("在任务与回放打开", "Open in Jobs & Replay")}
              </button>
            </div>
          </div>
        )}

        {loadErr && (
          <p className="msg-error" style={{ margin: "12px" }}>
            {loadErr}
          </p>
        )}
        {(loading || (!detail && !loadErr)) && (
          <p className="footnote" style={{ padding: "16px" }}>
            {t("正在加载命令内容与参数…", "Loading script and parameters…")}
          </p>
        )}
        {detail && (
          <>
            {!detail.job.file_apply && <RiskList risks={detail.risks} />}
            {detail.job.file_apply ? (
              <FileDiff detail={detail} />
            ) : (
              <ScriptCode script={detail.script} risks={detail.risks} />
            )}
            {!detail.job.file_apply && (
              <div className="insp-sec">
                <div className="insp-label">
                  <span>{t("环境变量（默认遮盖）", "Environment variables (masked)")}</span>
                  <span>
                    {t("{n} 项覆盖", "{n} overrides", {
                      n: detail.job.env_overrides?.length ?? 0,
                    })}
                  </span>
                </div>
                <EnvironmentList
                  env={detail.execution.env}
                  overrides={detail.job.env_overrides}
                  shown={shownEnv}
                  toggle={(name) =>
                    setShownEnv((prev) => {
                      const next = new Set(prev);
                      if (next.has(name)) next.delete(name);
                      else next.add(name);
                      return next;
                    })
                  }
                />
              </div>
            )}
          </>
        )}
      </div>

      {requiresExplicitReview && (
        <label className="appr-review footnote">
          <input
            type="checkbox"
            checked={Boolean(
              digestReady &&
                detail &&
                reviewedDigest ===
                  `${currentJob?.job_id}:${detail.job.execution_digest}`,
            )}
            disabled={!digestReady || busy}
            onChange={(e) =>
              setReviewedDigest(
                e.target.checked && digestReady && detail
                  ? `${currentJob?.job_id}:${detail.job.execution_digest}`
                  : "",
              )
            }
          />{" "}
          {t("我已审阅此项请求的目标和完整内容", "I have reviewed the target and full content of this request")}
        </label>
      )}
      <div className="dock-foot">
        <Popover.Root>
          <Popover.Trigger asChild>
            <button
              type="button"
              className="link-btn subtle"
              style={{ fontSize: "11.5px" }}
            >
              {t("执行说明", "Execution info")}
            </button>
          </Popover.Trigger>
          <Popover.Portal>
            <Popover.Content
              side="top"
              align="start"
              sideOffset={6}
              collisionPadding={8}
              className="popover-menu radix-popover-surface"
              style={{ maxWidth: "300px", padding: "10px 12px" }}
            >
              <div className="popover-head" style={{ padding: "0 0 6px" }}>
                {t("审批与留存说明", "Approval & retention")}
              </div>
              <p className="footnote" style={{ margin: 0, lineHeight: 1.55 }}>
                {t(
                  "批准后将严格按上方展示的内容执行；若中途断线导致远端状态未知，请先人工核实后再决定是否重试。执行记录在本机加密保留 30 天。",
                  "Approved jobs execute strictly as shown above. If a disconnect leaves remote state unknown, verify manually before retrying. Execution records are encrypted locally for 30 days.",
                )}
              </p>
            </Popover.Content>
          </Popover.Portal>
        </Popover.Root>
        <div style={{ display: "flex", gap: "7px" }}>
          <button
            type="button"
            className="btn danger"
            disabled={busy || !digestReady}
            title={t("拒绝 ({key})", "Reject ({key})", { key: isMac ? "⌘⌫" : "Ctrl Backspace" })}
            onClick={() => decide(false)}
          >
            {t("拒绝", "Reject")}
          </button>
          <button
            type="button"
            className="btn primary"
            disabled={busy || !digestReady || !reviewSatisfied}
            title={t("批准并执行 ({key})", "Approve & run ({key})", { key: isMac ? "⌘↵" : "Ctrl Enter" })}
            onClick={() => decide(true)}
          >
            {busy ? t("处理中…", "Working…") : `${t("批准执行", "Approve & run")}${isMac ? " ⌘↵" : ""}`}
          </button>
        </div>
      </div>
    </>
  );
}
