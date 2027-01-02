import { Button, ButtonBase, IconButton } from "../../shared/ui/Controls";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { desktopCall } from "../../api";
import { useApprovalQueue, type Approval } from "../../app/state/approvalQueue";
import { useCoreDataStore } from "../../app/state/coreStore";
import {
  jobSummary,
  useApprovalHistory,
  type ApprovalSummary,
  type Receipt,
} from "../../app/state/stores/approvalHistory";
import { useNavigationStore } from "../../app/state/tabsStore";
import { formatDateLocale, useI18n } from "../../shared/i18n";
import { EmptyState } from "../../shared/patterns/EmptyState";
import { Icon } from "../../shared/ui/Icon";
import { hasOpenModal, Modal } from "../../shared/patterns/Modal";
import { AICaller } from "../jobs";
import { SecretApproval, WorkspaceApproval } from "./AccessApprovals";
import { ApprovalCountdown } from "./ApprovalCountdown";
import { JobApproval } from "./JobApproval";
import { useDecision } from "./useDecision";

function useMessageText(row: ApprovalSummary) {
  const { t } = useI18n();
  switch (row.category) {
    case "terminal":
      return { category: t("终端创建", "Terminal creation"), title: t("申请创建并控制终端", "Create and control terminal"), action: t("核对终端", "Review terminal") };
    case "kube":
      return {category: "Kubernetes", title: row.jobTitle ?? "Kubernetes", action: t("核对目标","Review target")};
    case "workspace":
      return {
        category: t("会话授权", "Session access"),
        title: row.project
          ? t("申请访问「{name}」", "Access “{name}”", { name: row.project })
          : t("申请访问项目", "Request workspace access"),
        action: row.project ? t("查看详情", "View details") : t("选择项目", "Choose workspace"),
      };
    case "secret":
      if (!row.host) return {
        category: t("创建机密", "Create secrets"),
        title: t("申请创建 {n} 项机密", row.count === 1 ? "Create {n} secret" : "Create {n} secrets", { n: row.count }),
        action: t("填写并审阅", "Review secrets"),
      };
      return {
        category: t("机密写入审批", "Review secret writes"),
        title: t("申请写入 {n} 项机密", row.count === 1 ? "Write {n} secret" : "Write {n} secrets", { n: row.count }),
        action: t("填写并审阅", "Review secrets"),
      };
    case "file":
      return {
        category: t("文件修改", "File change"),
        title: t("申请修改文件", "File change request"),
        action: t("查看变更", "Review changes"),
      };
    case "command":
      return {
        category: t("命令执行", "Execution"),
        title: t("申请执行命令", "Command request"),
        action: t("审阅命令", "Review command"),
      };
  }
}

function MessageContent({ row }: { row: ApprovalSummary }) {
  const { t } = useI18n();
  return (
    <dl className="approval-facts">
      <dt>{t("发起方", "Caller")}</dt>
      <dd><AICaller caller={row.caller} /></dd>
      {row.category === "kube" && <>
        <dt>{t("项目", "Workspace")}</dt><dd>{row.project}</dd>
        <dt>Context</dt><dd>{row.environment}</dd>
      </>}
      {row.category === "workspace" && (
        <>
          <dt>{t("会话", "Session")}</dt>
          <dd>{row.session}</dd>
          <dt>{t("目录", "Directory")}</dt>
          <dd><code title={row.directory}>{row.directory}</code></dd>
        </>
      )}
      {row.category === "secret" && (
        <>
          <dt>{t("项目", "Project")}</dt><dd>{row.project}</dd>
          <dt>{t("环境", "Environment")}</dt><dd>{row.environment}</dd>
        </>
      )}
      {row.host && (
        <>
          <dt>{t("主机", "Host")}</dt>
          <dd className="approval-host">
            {row.host}
            {row.production && <span className="approval-prod">{t("生产主机", "Production")}</span>}
          </dd>
        </>
      )}
      {row.category !== "kube" && row.jobTitle && (
        <>
          <dt>{t("任务", "Job")}</dt><dd>{row.jobTitle}</dd>
        </>
      )}
      {row.path && (
        <>
          <dt>{t("文件", "File")}</dt><dd><code title={row.path}>{row.path}</code></dd>
        </>
      )}
    </dl>
  );
}

const icons = { terminal: "terminal", kube: "serverPlus", workspace: "sessionAccess", secret: "secretKey", command: "terminal", file: "file" } as const;

function MessageRow({
  row,
  time,
  children,
  exitRef,
}: {
  row: ApprovalSummary;
  time?: ReactNode;
  children?: ReactNode;
  exitRef?: React.Ref<HTMLLIElement>;
}) {
  const { title } = useMessageText(row);
  return (
    <li className="approval-message" ref={exitRef} inert={Boolean(exitRef)}>
      <div className="approval-heading">
        <Icon name={icons[row.category]} />
        <strong>{title}</strong>
        {time}
      </div>
      <MessageContent row={row} />
      <div className="approval-links">{children}</div>
    </li>
  );
}

// Only a completed receipt can leave an animated row. Never retain a live
// request, its form or its event handlers after removal from the queue.
function PendingMessages({ pending, selected }: { pending: Approval[]; selected: string }) {
  const receipt = useApprovalHistory((s) => s[0]);
  const [keys, setKeys] = useState(() => pending.map((item) => item.key));
  const exiting = useRef<HTMLLIElement>(null);
  const index = receipt && keys.length === pending.length + 1 ? keys.indexOf(receipt.key) : -1;

  useLayoutEffect(() => {
    const next = pending.map((item) => item.key);
    const row = exiting.current;
    if (!row || window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      setKeys(next);
      return;
    }
    const animation = row.animate([
      { height: row.offsetHeight + "px" },
      { height: "0", opacity: 0, paddingBlock: "0", borderWidth: "0" },
    ], { duration: 180, easing: getComputedStyle(row).getPropertyValue("--ease"), fill: "forwards" });
    animation.onfinish = () => setKeys(next);
    return () => {
      animation.onfinish = null;
      animation.cancel();
    };
  }, [pending]);

  const rows = pending.map((item) => (
    <RequestMessage key={item.key} item={item} active={selected === item.key} />
  ));
  if (index >= 0 && receipt) {
    rows.splice(index, 0, <MessageRow key={receipt.key} row={receipt} exitRef={exiting} />);
  }
  return <ul className="approval-messages">{rows}</ul>;
}

function ReviewButton({ label, open, busy, onOpen }: {
  label: string;
  open: boolean;
  busy?: boolean;
  onOpen: () => void;
}) {
  const button = useRef<HTMLButtonElement>(null);
  const wasOpen = useRef(false);
  useEffect(() => {
    // Approval dialogs can open from the palette too, outside a Radix trigger.
    if (wasOpen.current && !open && !hasOpenModal() && document.activeElement === document.body) {
      button.current?.focus();
    }
    wasOpen.current = open;
  }, [open]);

  return (
    <Button
      ref={button}
      size="sm"
      aria-haspopup="dialog"
      aria-expanded={open}
      disabled={busy}
      onClick={onOpen}
    >
      {label}
      <Icon name="chevron" />
    </Button>
  );
}

function RequestMessage({ item, active }: { item: Approval; active: boolean }) {
  const { t } = useI18n();
  const open = useNavigationStore((s) => s.openApproval);
  const close = useNavigationStore((s) => s.closeApproval);
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const host = useCoreDataStore((s) => (item.hostId ? s.hostMap.get(item.hostId) : undefined));
  const access = item.kind === "workspace" ? item.request : undefined;
  const suggested = access && workspaces?.find((w) => w.id === access.suggested_workspace_id);
  const summary: ApprovalSummary =
    item.kind === "terminal"
      ? { category: "terminal", key: item.key, caller: item.request.caller, host: host?.name ?? item.request.host_id,
          production: host?.production, session: item.request.session_id, jobTitle: t("创建终端 #{n} 并授予输入控制", "Create terminal #{n} with input control", { n: item.request.terminal_number }) }
      : item.kind === "kube"
      ? { category: "kube", key: item.key, caller: item.request.caller, environment: item.request.context,
          jobTitle: item.request.action === "scale"
            ? t("扩缩容", "Scale") + " · " + item.request.query.namespace + "/" + item.request.deployment + " · " + item.request.before + " → " + item.request.desired
            : [item.request.action === "control" ? t("终端控制权","Terminal control")
              : ["terminal", "open_control"].includes(item.request.action ?? "") ? t("Pod 终端","Pod terminal")
              : item.request.action === "follow" ? t("实时日志","Live logs")
              : item.request.query.resource === "logs" ? t("容器日志","Container logs")
              : [item.request.query.operation, item.request.query.resource, item.request.query.name].filter(Boolean).join(" "), item.request.query.namespace, item.request.query.pod, item.request.query.container].filter(Boolean).join(" / "),
          project: workspaces?.find(w => w.id === item.request.query.workspace_id)?.name ?? item.request.query.workspace_id }
      : item.kind === "workspace"
      ? {
          category: "workspace",
          key: item.key,
          caller: item.request.caller,
          project: suggested?.name,
          session: item.request.session_id,
          directory: item.request.directory,
        }
      : item.kind === "secret"
        ? {
            category: "secret",
            key: item.key,
            caller: item.request.caller,
            project: workspaces?.find((w) => w.id === item.request.workspace)?.name ?? item.request.workspace,
            environment: item.request.environment,
            count: item.request.items?.length ?? 0,
            host: host?.name ?? item.request.host,
            production: host?.production,
          }
        : jobSummary(item.request, host);
  const stopAll = item.kind === "kube" && item.request.action === "scale" && item.request.desired === 0;
  const state = useDecision(summary);
  const { category, action } = useMessageText(summary);
  const { expiresAt } = item;

  function respond(workspaceId?: string) {
    if (!access || !(Date.parse(access.expires_at) > Date.now())) return;
    const target = workspaces?.find((w) => w.id === workspaceId);
    if (workspaceId !== undefined && !target) return;
    void state.decide(
      target ? "allow" : "reject",
      () => desktopCall("RespondWorkspaceAccess", access.id, target?.id ?? "", Boolean(target)),
      undefined,
      target?.name,
    );
  }

  return (
    <MessageRow row={summary} time={<ApprovalCountdown expiresAt={expiresAt} />}>
      <ReviewButton label={action} open={active} busy={state.busy} onOpen={() => open(item.key)} />
      {access && (
        <>
          <Button variant="danger" size="sm" loading={!active && state.pending === "reject"} disabled={state.busy} onClick={() => respond()}>
            {t("拒绝", "Reject")}
          </Button>
          {suggested && (
            <Button
              variant="primary" size="sm"
              loading={!active && state.pending === "allow"} disabled={state.busy}
              title={t("授权访问「{name}」", "Allow access to “{name}”", { name: suggested.name })}
              onClick={() => respond(suggested.id)}
            >
              {t("同意", "Allow")}
            </Button>
          )}
        </>
      )}
      {!active && state.error && <div role="alert">{state.error}</div>}
      {active &&
        (item.kind === "job" ? (
          <JobApproval currentJob={item.request} state={state} close={close} />
        ) : (
          <Modal
            fadeOnClose
            title={item.kind === "kube" && item.request.action === "scale"
              ? t("申请调整 Deployment 副本数","Review Deployment scaling") : category}
            close={close}
            busy={state.busy}
            className={`approval-detail ${item.kind}-approval`}
            titleBadge={<ApprovalCountdown expiresAt={expiresAt} />}
          >
            {item.kind === "terminal" ? (
              <>
                <div className="dialog-body kube-stack">
                  <MessageContent row={summary} />
                  <dl className="approval-facts">
                    <dt>{t("会话", "Session")}</dt><dd><code>{item.request.session_id}</code></dd>
                    <dt>{t("连接", "Connection")}</dt><dd><code>{item.request.connection_id}</code></dd>
                    <dt>{t("终端", "Terminal")}</dt><dd><code>{item.request.terminal_id}</code> · {item.request.columns} × {item.request.rows}</dd>
                  </dl>
                  <p>{t("批准后创建远端交互会话，并允许当前 AI 会话读取屏幕、输入命令。人工接管或收回授权会立即停止 AI 输入。", "Approval opens a remote session and allows this AI session to read and send input. Human takeover or revocation immediately stops AI input.")}</p>
                </div>
                <div className="dialog-foot approval-actions">
                  {state.error && <p role="alert">{state.error}</p>}
                  {(["reject", "allow"] as const).map(decision => (
                    <Button key={decision} variant={decision === "allow" ? "primary" : "danger"} loading={state.pending === decision} disabled={state.busy}
                      onClick={() => void state.decide(decision, async () => {
                        const result = await desktopCall("RespondTerminalRequest", item.request.request_id, decision);
                        if ((decision === "allow" && result.error) || result.request?.state !== (decision === "allow" ? "approved" : "rejected")) throw new Error(result.error?.message ?? t("终端申请已失效", "Terminal request expired"));
                      })}>
                      {decision === "allow" ? t("允许创建与控制", "Allow creation and control") : t("拒绝", "Reject")}
                    </Button>
                  ))}
                </div>
              </>
            ) : item.kind === "kube" ? (
              <>
                <div className="dialog-body kube-stack">
                <MessageContent row={summary}/>
                <dl className="kube-facts">
                  <dt>{t("命名空间","Namespace")}</dt><dd>{item.request.query.namespace}</dd>
                  {item.request.deployment && <><dt>Deployment</dt><dd>{item.request.deployment}</dd></>}
                  {item.request.query.pod && <><dt>Pod</dt><dd>{item.request.query.pod}</dd></>}
                  {item.request.query.container && <><dt>{t("容器","Container")}</dt><dd>{item.request.query.container}</dd></>}
                  {!item.request.query.pod && !item.request.deployment && <><dt>{t("资源","Resource")}</dt><dd>{item.request.query.resource}</dd></>}
                  <dt>{t("集群 ID","Cluster ID")}</dt><dd><code>{item.request.query.cluster_id}</code></dd>
                </dl>
                {item.request.diff ? <>
                  <strong>{t("资源变更预检已通过", "Resource preflight passed")}</strong>
                  <pre>{item.request.diff}</pre>
                  <p>{t("请核对隐私过滤后的请求对象、变更字段和前后摘要。批准绑定完整载荷，目标身份或版本变化会停止写入。", "Review the filtered request object, changed fields and before/after digests. Approval binds the complete payload. Identity or version changes stop the write.")}</p>
                </> : item.request.action==="scale" ? <>
                  <strong className="kube-delta">{t("副本数","Replicas")}　{item.request.before} → {item.request.desired}</strong>
                  <p>{t("集群预检已通过，尚未写入。", "Cluster preflight passed. No write sent yet.")}</p>
                  <p className={stopAll?"msg-error":undefined}>{item.request.desired===0?t("缩容至零将停止所有副本。","Scaling to zero stops all replicas."):t("仅允许本次副本数变更。目标或版本变化将停止写入。","Approve only this replica change. A changed version or target aborts the write.")}</p>
                </> : <p>{item.request.action==="control"?t("允许 AI 在此终端剩余会话内输入任意命令，可能访问挂载凭据。人工接管后 AI 读写立即停止。","Allow arbitrary AI input for the rest of this session, including potential access to mounted credentials. Takeover ends AI access."):
                  item.request.action==="open_control"?t("创建容器终端并允许 AI 读取和输入，最长 10 分钟。人工接管立即停止 AI 读写。", "Create a Pod terminal with AI screen and input access for up to 10 minutes. Human takeover stops AI access."):
                  item.request.action==="terminal"?t("打开容器 /bin/sh 并允许 AI 读取屏幕，最长 10 分钟。输入需另行授权，终端可能访问挂载凭据。","Open /bin/sh and allow AI screen reads for up to 10 minutes. Input requires separate approval. The shell may access mounted credentials."):
                  item.request.action==="follow"?t("允许 AI 跟踪容器脱敏日志，最长 10 分钟，最多 4 MiB。","Allow live filtered logs for up to 10 minutes or 4 MiB."):
                  item.request.query.resource === "logs" ? t("允许 AI 读取该容器最近一小时内的脱敏日志样本。","Allow a filtered sample of this container’s logs from the last hour.") : t("允许 AI 读取一次资源摘要。","Allow a single resource summary request.")}</p>}
                {(item.request.session || item.request.identity) && <details>
                  <summary>{t("会话与资源标识","Session and resource identifiers")}</summary>
                  <dl className="approval-facts">
                    {item.request.session && <><dt>{t("会话","Session")}</dt><dd><code>{item.request.session}</code></dd></>}
                    {item.request.identity && <><dt>{t("资源标识","Identity")}</dt><dd><code>{item.request.identity}</code></dd></>}
                  </dl>
                </details>}
                </div>
                <div className="dialog-foot approval-actions">
                  {state.error && <p role="alert">{state.error}</p>}
                  <Button className="approval-deny" loading={state.pending === "reject"} disabled={state.busy} onClick={()=>void state.decide("reject",()=>desktopCall("RespondKube",item.request.id,false))}>{t("拒绝","Reject")}</Button>
                  <Button variant={stopAll ? "danger" : "primary"} loading={state.pending === "allow"} disabled={state.busy} onClick={()=>void state.decide("allow",()=>desktopCall("RespondKube",item.request.id,true))}>
                    {stopAll?t("允许本次停止全部副本","Allow stopping all replicas once"):t("仅本次允许","Allow once")}
                  </Button>
                </div>
              </>
            ) : item.kind === "workspace" ? (
              <WorkspaceApproval request={item.request} respond={respond} state={state} />
            ) : (
              <SecretApproval request={item.request} state={state} />
            )}
          </Modal>
        ))}
    </MessageRow>
  );
}

function HandledMessage({ row }: { row: Receipt }) {
  const { t } = useI18n();
  const { category, title } = useMessageText(row);
  const [open, setOpen] = useState(false);
  const date = new Date(row.at);
  const result =
    row.outcome === "reject"
      ? t("已拒绝", "Rejected")
      : row.outcome === "save"
        ? t("仅保存", "Saved only")
        : row.category === "secret"
          ? t("已允许写入", "Writes allowed")
          : t("已同意", "Approved");
  return (
    <MessageRow
      row={row}
      time={
        <time title={date.toLocaleString(formatDateLocale())}>
          {date.toLocaleTimeString(formatDateLocale(), { hour: "2-digit", minute: "2-digit", hour12: false })}
        </time>
      }
    >
      <span className={`approval-result ${row.outcome}`}>{result}</span>
      <ReviewButton label={t("查看详情", "View details")} open={open} onOpen={() => setOpen(true)} />
      {open && (
        <Modal fadeOnClose title={category} close={() => setOpen(false)} className="approval-detail">
          <div className="dialog-body access-review">
            <h3>{title}</h3>
            <MessageContent row={row} />
            <div className="approval-receipt">
              {result} · {date.toLocaleString(formatDateLocale())}
            </div>
          </div>
        </Modal>
      )}
    </MessageRow>
  );
}

export function ApprovalDock() {
  const { t } = useI18n();
  const pending = useApprovalQueue();
  const history = useApprovalHistory();
  const selected = useNavigationStore((s) => s.approvalKey);
  const close = useNavigationStore((s) => s.closeApproval);
  const setDockMode = useNavigationStore((s) => s.setDockMode);
  const [handled, setHandled] = useState(false);

  useEffect(() => {
    if (!selected) return;
    if (!pending.some((item) => item.key === selected)) close();
    else setHandled(false);
  }, [selected, pending, close]);

  return (
    <>
      <div className="dock-head">
        <span className="dock-title">{t("AI 审批", "AI Approvals")}</span>
        <IconButton
          aria-label={t("收起审批面板", "Collapse approvals panel")}
          title={t("收起 (Esc)", "Collapse (Esc)")}
          onClick={() => setDockMode(null)}
        >
          <Icon name="close" />
        </IconButton>
      </div>
      <div className="approval-switch">
        <ButtonBase aria-pressed={!handled} onClick={() => setHandled(false)}>
          {t("待处理", "Pending")} <span className="num">{pending.length}</span>
        </ButtonBase>
        <ButtonBase aria-pressed={handled} onClick={() => setHandled(true)}>
          {t("已处理", "Handled")}
        </ButtonBase>
      </div>
      <div key={handled ? "history" : "pending"} className="dock-scroll approval-inbox">
        {handled && (
          <div className="approval-retention">
            {t("仅显示本次打开应用后处理的最近 100 项。", "Last 100 decisions since the app opened.")}
          </div>
        )}
        {handled ? (
          <ul className="approval-messages">
            {history.map((row) => <HandledMessage key={row.key} row={row} />)}
          </ul>
        ) : (
          <PendingMessages pending={pending} selected={selected} />
        )}
        {!(handled ? history : pending).length && (
          <EmptyState
            icon="approval"
            title={
              handled
                ? t("暂无已处理的申请", "No decisions yet")
                : t("没有待处理的申请", "No pending approvals")
            }
          />
        )}
      </div>
    </>
  );
}
