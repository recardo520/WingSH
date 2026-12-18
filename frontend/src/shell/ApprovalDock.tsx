import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { desktopCall } from "../api";
import { useApprovalQueue, type Approval } from "../app/state/approvalQueue";
import { useCoreDataStore } from "../app/state/coreStore";
import {
  jobSummary,
  useApprovalHistory,
  type ApprovalSummary,
  type Receipt,
} from "../app/state/stores/approvalHistory";
import { useNavigationStore } from "../app/state/tabsStore";
import { formatDateLocale, useI18n } from "../shared/i18n";
import { EmptyState } from "../shared/ui/EmptyState";
import { Icon } from "../shared/ui/Icon";
import { hasOpenModal, Modal } from "../shared/ui/Modal";
import { AICaller } from "./AICaller";
import { SecretApproval, WorkspaceApproval } from "./AccessApprovals";
import { ApprovalCountdown } from "./ApprovalCountdown";
import { JobApproval } from "./JobApproval";
import { useDecision } from "./useDecision";

function useMessageText(row: ApprovalSummary) {
  const { t } = useI18n();
  switch (row.category) {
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
      {row.jobTitle && (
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

const icons = { workspace: "sessionAccess", secret: "secretKey", command: "terminal", file: "file" } as const;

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
    <button
      ref={button}
      type="button"
      className="btn sm approval-more"
      aria-haspopup="dialog"
      aria-expanded={open}
      disabled={busy}
      onClick={onOpen}
    >
      {label}
      <Icon name="chevron" />
    </button>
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
    item.kind === "workspace"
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
          <button type="button" className="btn sm danger" disabled={state.busy} onClick={() => respond()}>
            {t("拒绝", "Reject")}
          </button>
          {suggested && (
            <button
              type="button"
              className="btn sm primary"
              disabled={state.busy}
              title={t("授权访问「{name}」", "Allow access to “{name}”", { name: suggested.name })}
              onClick={() => respond(suggested.id)}
            >
              {t("同意", "Allow")}
            </button>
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
            title={category}
            close={close}
            busy={state.busy}
            className={`approval-detail ${item.kind}-approval`}
            titleBadge={<ApprovalCountdown expiresAt={expiresAt} />}
          >
            {item.kind === "workspace" ? (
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
      <div className="approval-switch">
        <button type="button" aria-pressed={!handled} onClick={() => setHandled(false)}>
          {t("待处理", "Pending")} <span className="num">{pending.length}</span>
        </button>
        <button type="button" aria-pressed={handled} onClick={() => setHandled(true)}>
          {t("已处理", "Handled")}
        </button>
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
