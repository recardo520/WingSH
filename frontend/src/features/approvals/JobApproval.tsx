import { Toolbar } from "../../shared/patterns";
import { Button, Checkbox, Input, LinkButton } from "../../shared/ui/Controls";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import * as Popover from "@radix-ui/react-popover";
import { desktopCall, errorText, isMac, jobName, type Detail, type Job } from "../../api";
import { AccountPasswordFields, isSecretFile, secretKinds } from "../privacy";
import { FileDiff } from "../files";
import { AICaller, EnvironmentList, RiskList, ScriptCode } from "../jobs";
import { Modal } from "../../shared/patterns/Modal";
import { useI18n, message } from "../../shared/i18n";
import { useActiveWorkspace, useCoreDataStore, useFeedbackStore } from "../../app/state/coreStore";
import type { DecisionState } from "./useDecision";
import { useNavigationStore } from "../../app/state/tabsStore";

import { ApprovalCountdown } from "./ApprovalCountdown";

// Only a mounted job review can load execution details or register job shortcuts.
export function JobApproval({
  currentJob,
  state,
  close,
}: {
  currentJob: Job;
  state: DecisionState;
  close: () => void;
}) {
  const { t, isEn } = useI18n();
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const activeWorkspace = useActiveWorkspace();
  const { busy, error, decide: send } = state;
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);

  const [loadedDetail, setDetail] = useState<Detail | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadErr, setLoadErr] = useState("");
  const [shownEnv, setShownEnv] = useState<Set<string>>(() => new Set());
  const fields = useRef<HTMLFormElement>(null);
  const [rememberDigest, setRememberDigest] = useState("");
  const [reviewedDigest, setReviewedDigest] = useState("");

  // A changed digest invalidates both the visible content and the review checkbox.
  const detail =
    loadedDetail?.job.job_id === currentJob.job_id &&
    (!currentJob.execution_digest || loadedDetail.job.execution_digest === currentJob.execution_digest)
      ? loadedDetail
      : null;

  useEffect(() => {
    setDetail(null);
    setRememberDigest("");
    setReviewedDigest("");
    setLoadErr("");
    setShownEnv(new Set());
    let alive = true;
    const targetJobId = currentJob.job_id;
    setLoading(true);
    void desktopCall("Details", targetJobId)
      .then((d) => {
        if (!alive) return;
        if (
          d.job.job_id !== targetJobId ||
          !d.job.execution_digest ||
          (currentJob.execution_digest && d.job.execution_digest !== currentJob.execution_digest)
        ) {
          setLoadErr(t("任务内容已变化，请关闭并重新审阅。", "This job changed. Close and review it again."));
          return;
        }
        setDetail(d);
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
  }, [currentJob.job_id, currentJob.execution_digest, t]);

  const workspaceId = detail?.secret_review?.workspace;
  const project = useCoreDataStore((s) => s.snapshot?.workspaces.find((w) => w.id === workspaceId)?.name);
  const missing = detail?.secret_review?.missing ?? [];
  const digestReady = Boolean(!loading && detail?.job.execution_digest);
  const canReview = !detail?.job.file_apply?.project_secret || Boolean(detail.secret_review);
  const remember = Boolean(detail?.secret_review?.new_scope && rememberDigest && rememberDigest === detail.job.execution_digest);

  const targetHost = hostMap.get(currentJob.host_id);
  const requiresExplicitReview = Boolean(
    targetHost?.production || detail?.secret_review?.new_scope || detail?.execution.sudo_secret || detail?.risks?.some((r) => r.level === "high"),
  );
  const reviewSatisfied =
    !requiresExplicitReview ||
    (digestReady &&
      Boolean(detail) &&
      reviewedDigest === `${currentJob.job_id}:${detail?.job.execution_digest}`);

  const decide = (allow: boolean, saveOnly = false) => {
    const deadline = Date.parse(currentJob.approval_expires_at);
    if (
      (deadline > 0 && deadline <= Date.now()) ||
      !detail ||
      busy ||
      !digestReady ||
      (allow && (!reviewSatisfied || !canReview))
    ) {
      return;
    }
    const fill = (allow || saveOnly) && missing.length > 0;
    if (fill && !fields.current?.reportValidity()) return;
    const jid = currentJob.job_id;
    const digest = detail.job.execution_digest;
    const title = `${targetHost?.name ?? currentJob.host_id} · ${jobName(currentJob)}`;
    setReviewedDigest("");
    void send(saveOnly ? "save" : allow ? "allow" : "reject", async () => {
      if (fill || (allow && remember)) {
        const data = fill ? new FormData(fields.current!) : undefined;
        await desktopCall("DecideProjectSecrets", {
          id: jid, digest, action: saveOnly ? "job_save" : remember ? "job_remember" : "job_once",
          values: Object.fromEntries(missing.filter(i => !isSecretFile(i.type) && i.type !== "account_password").map(i => [i.key, String(data?.get(i.key) ?? "")])),
          credentials: Object.fromEntries(missing.filter(i => i.type === "account_password").map(i => [i.key, {
            username: String(data?.get(`${i.key}.username`) ?? ""),
            password: String(data?.get(`${i.key}.password`) ?? ""),
          }])),
          files: missing.filter(i => isSecretFile(i.type)).map(i => i.key),
        });
        fields.current?.reset();
        if (saveOnly) {
          pushToast(t("机密已保存，未执行任务。", "Secrets saved. Job not executed."), "ok");
          return;
        }
      } else await desktopCall("Approve", jid, digest, allow);
      pushToast(
        allow
          ? message("已批准：{title}", "Approved: {title}", { title })
          : message("已拒绝：{title}", "Rejected: {title}", { title }),
        allow ? "ok" : "warn",
      );
    });
  };

  function shortcut(e: KeyboardEvent<HTMLDivElement>) {
    if (e.repeat || e.nativeEvent.isComposing || e.keyCode === 229 || e.defaultPrevented) return;
    if (!(e.target instanceof HTMLElement) || !e.target.closest(".job-approval")) return;
    if (e.target.closest("textarea, input:not([type=checkbox]), [contenteditable=true]")) return;
    if ((e.metaKey || e.ctrlKey) && !e.altKey && (e.key === "Enter" || e.key === "Backspace")) {
      e.preventDefault();
      decide(e.key === "Enter");
    }
  }

  const jumpHost = targetHost?.jump_host_id ? hostMap.get(targetHost.jump_host_id) : undefined;

  return (
    <div onKeyDown={shortcut}>
      <Modal
        fadeOnClose
        title={currentJob.file_apply ? t("文件修改审批", "Review file change") : t("任务审批", "Review job")}
        className={currentJob.file_apply ? "approval-detail job-approval file-approval" : "approval-detail job-approval"}
        size="lg"
        close={close}
        busy={busy}
        titleBadge={<ApprovalCountdown expiresAt={currentJob.approval_expires_at} />}
      >
        <div className="dialog-body job-review">
          <div className="appr-meta">
            <div className="approval-heading">
              <h3>{jobName(currentJob)}</h3>
              <LinkButton
                tone="subtle"
                disabled={busy}
                onClick={() => {
                  close();
                  openHostTasks(currentJob.host_id, currentJob.job_id);
                }}
              >
                {t("在任务与回放打开", "Open in Jobs & Replay")}
              </LinkButton>
            </div>
            <dl className="approval-facts">
              <dt>{t("发起方", "Caller")}</dt><dd><AICaller caller={currentJob.caller} /></dd>
              <dt>{t("目标主机", "Target host")}</dt>
              <dd className="approval-host">
                {targetHost?.proxy_version ? "ProxyCommand → " : jumpHost ? `${jumpHost.name} → ` : ""}
                {targetHost?.name ?? currentJob.host_id}
                {targetHost?.production && <span className="approval-prod">{t("生产主机", "Production")}</span>}
                {activeWorkspace && !activeWorkspace.host_ids.includes(currentJob.host_id) && (
                  <span className="approval-other">{t("其他项目", "Other workspace")}</span>
                )}
              </dd>
              {currentJob.remote_user && currentJob.target_address && (
                <>
                  <dt>{t("连接地址", "Connection")}</dt>
                  <dd><code>{currentJob.remote_user}@{currentJob.target_address}:{currentJob.target_port}</code></dd>
                </>
              )}
              {detail?.execution.sudo_secret ? (
                <>
                  <dt>{t("认证机密", "Authentication secret")}</dt>
                  <dd><code>{project ?? workspaceId} / {detail.execution.sudo_environment} / {detail.execution.sudo_secret}</code></dd>
                  <dt>{t("执行身份", "Run as")}</dt><dd>root · sudo</dd>
                </>
              ) : !currentJob.file_apply && (
                <>
                  <dt>{t("执行环境", "Execution")}</dt>
                  <dd>
                    <code>{detail?.execution.interpreter || t("读取中…", "Loading…")} · {detail?.execution.cwd || "—"}</code>
                    {" · "}
                    {t("限时 {timeout}", "Timeout {timeout}", {
                      timeout: detail?.execution.run_timeout_ms ? `${detail.execution.run_timeout_ms / 1000}s` : "—",
                    })}
                    {t(" · 非交互执行", " · Non-interactive")}
                  </dd>
                </>
              )}
              {detail?.restored_aliases ? (
                <>
                  <dt>{t("隐私保护", "Privacy")}</dt>
                  <dd className="approval-result">
                    {t("已还原 {n} 处代号", "Restored {n} aliases", { n: detail.restored_aliases })}
                    {detail.source_host_ids?.length
                      ? t("（来源：{hosts}）", " (from: {hosts})", {
                          hosts: detail.source_host_ids
                            .map((id) => hostMap.get(id)?.name ?? id)
                            .join(isEn ? ", " : "、"),
                        })
                      : ""}
                  </dd>
                </>
              ) : null}
            </dl>
          </div>

          {loadErr && (
            <p className="msg-error" role="alert">
              {loadErr}
            </p>
          )}
          {(loading || (!detail && !loadErr)) && (
            <p className="footnote" role="status">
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
              {missing.length > 0 && (
                <form key={detail.job.execution_digest} className="insp-sec" ref={fields} autoComplete="off" onSubmit={e => e.preventDefault()}>
                  <strong>{t("填写缺失的机密", "Provide missing secrets")}</strong>
                  {missing.map(i => (
                    <div className="access-item" key={i.key}>
                      <p>{secretKinds(t)[i.type]} · {i.purpose}</p>
                      {isSecretFile(i.type) ? <span>{i.key} · {t("确认时选择文件", "Choose file on confirmation")}</span> : i.type === "account_password" ?
                        <AccountPasswordFields name={i.key} disabled={busy} /> :
                        <label className="access-input">{i.key}
                          <Input type="password" name={i.key} required disabled={busy}
                            autoComplete="new-password" spellCheck={false} />
                        </label>}
                    </div>
                  ))}
                </form>
              )}
              {!detail.job.file_apply && !detail.execution.sudo_secret && (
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

        {detail?.secret_review?.new_scope && (
          <label className="appr-review footnote">
            <Checkbox checked={remember} disabled={!digestReady || busy}
              onChange={(e) => setRememberDigest(e.target.checked ? detail.job.execution_digest : "")} />{" "}
            {t("记住此使用范围，后续按主机和机密策略执行。未勾选仅允许本次。", "Remember this scope under host and secret policies. Unchecked allows this use only.")}
          </label>
        )}
        {requiresExplicitReview && (
          <label className="appr-review footnote">
            <Checkbox
              checked={Boolean(
                digestReady &&
                  detail &&
                  reviewedDigest === `${currentJob.job_id}:${detail.job.execution_digest}`,
              )}
              disabled={!digestReady || busy}
              onChange={(e) =>
                setReviewedDigest(
                  e.target.checked && digestReady && detail
                    ? `${currentJob.job_id}:${detail.job.execution_digest}`
                    : "",
                )
              }
            />{" "}
            {t(
              "我已审阅此项请求的目标和完整内容",
              "I have reviewed the target and full content of this request",
            )}
          </label>
        )}
        <div className="dialog-foot approval-actions">
          {error && <div role="alert">{error}</div>}
          <Popover.Root>
            <Popover.Trigger asChild>
              <LinkButton
                tone="subtle"
                style={{ fontSize: "var(--text-small)", marginRight: "auto" }}
              >
                {t("执行说明", "Execution info")}
              </LinkButton>
            </Popover.Trigger>
            <Popover.Portal>
              <Popover.Content
                side="top"
                align="start"
                sideOffset={6}
                collisionPadding={8}
                className="popover-menu radix-popover-surface"
                style={{ maxWidth: "300px", padding: "var(--space-10) var(--space-12)" }}
              >
                <div className="popover-head" style={{ padding: "0 0 var(--space-6)" }}>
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
          <Toolbar layout="inline">
            <Button
              variant="danger"
              loading={state.pending === "reject"} disabled={busy || !digestReady}
              title={t("拒绝 ({key})", "Reject ({key})", { key: isMac ? "⌘⌫" : "Ctrl Backspace" })}
              onClick={() => decide(false)}
            >
              {t("拒绝", "Reject")}
            </Button>
            {missing.length > 0 && (
              <Button loading={state.pending === "save"} disabled={busy || !digestReady} onClick={() => decide(false, true)}>
                {t("仅保存", "Save only")}
              </Button>
            )}
            <Button
              variant="primary"
              loading={state.pending === "allow"}
              disabled={busy || !digestReady || !reviewSatisfied || !canReview}
              title={t("批准并执行 ({key})", "Approve & run ({key})", { key: isMac ? "⌘↵" : "Ctrl Enter" })}
              onClick={() => decide(true)}
            >
              {state.pending === "allow" ? t("处理中…", "Working…") : `${t("批准执行", "Approve & run")}${isMac ? " ⌘↵" : ""}`}
            </Button>
          </Toolbar>
        </div>
      </Modal>
    </div>
  );
}
