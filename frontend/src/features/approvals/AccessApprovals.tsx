import { Button, Input, Select } from "../../shared/ui/Controls";
import { useRef, useState } from "react";
import { desktopCall, type WorkspaceAccessRequest } from "../../api";
import { AccountPasswordFields, isSecretFile, secretKinds } from "../privacy";
import type { core_SecretPrompt } from "../../api/desktopContract";
import { useCoreDataStore } from "../../app/state/coreStore";
import { useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";
import { AICaller } from "../jobs";
import type { DecisionState } from "./useDecision";

export function WorkspaceApproval({
  request,
  state,
  respond,
}: {
  request: WorkspaceAccessRequest;
  state: DecisionState;
  respond: (workspaceId?: string) => void;
}) {
  const { t } = useI18n();
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const [selected, setSelected] = useState(request.suggested_workspace_id ?? "");
  const target = workspaces?.find((w) => w.id === selected);
  const { busy, error } = state;

  return (
    <>
      <section className="dialog-body access-review">
        <dl className="approval-facts">
          <dt>{t("发起方", "Caller")}</dt><dd><AICaller caller={request.caller} /></dd>
          <dt>{t("会话", "Session")}</dt><dd>{request.session_id}</dd>
          <dt>{t("本地项目目录", "Local directory")}</dt><dd><code>{request.directory}</code></dd>
        </dl>
        <div className="access-input">
          <label htmlFor="access-workspace">{t("授权项目", "Workspace")}</label>
          <Select
            id="access-workspace"
            value={target?.id ?? ""}
            disabled={busy}
            onChange={(e) => setSelected(e.target.value)}
          >
            <option value="">{t("选择项目", "Select workspace")}</option>
            {workspaces?.map((w) => (
              <option key={w.id} value={w.id}>
                {w.name}
              </option>
            ))}
          </Select>
        </div>
        <div className="access-note">
          <Icon name="info" />
          <span>
            {t(
              "此会话只能访问所选项目的主机，执行操作仍遵循主机审批策略。此授权不包含机密写入。",
              "This session can access only the selected workspace’s hosts. Host approval policies still apply. This does not grant secret writes.",
            )}
          </span>
        </div>
      </section>
      <div className="dialog-foot approval-actions">
        {error && <div role="alert">{error}</div>}
        <Button variant="danger" className="approval-deny" loading={state.pending === "reject"} disabled={busy} onClick={() => respond()}>
          {t("拒绝", "Reject")}
        </Button>
        <Button
          variant="primary"
          loading={state.pending === "allow"} disabled={busy || !target}
          onClick={() => target && respond(target.id)}
        >
          {state.pending === "allow" ? t("处理中…", "Working…") : t("授权此项目", "Allow workspace")}
        </Button>
      </div>
    </>
  );
}

export function SecretApproval({ request, state }: { request: core_SecretPrompt; state: DecisionState }) {
  const { t } = useI18n();
  const host = useCoreDataStore((s) => s.hostMap.get(request.host));
  const workspace = useCoreDataStore((s) => s.snapshot?.workspaces.find((w) => w.id === request.workspace));
  const entries = useCoreDataStore((s) => s.snapshot?.project_secrets?.entries);
  const saved = new Set(
    entries
      ?.filter((e) => e.workspace === request.workspace && e.environment === request.environment)
      .map((e) => e.key),
  );
  const local = !request.host;
  const items = request.items ?? [];
  const { decide, busy, error } = state;
  const formRef = useRef<HTMLFormElement>(null);

  function respond(action: "reject" | "save" | "allow") {
    const form = formRef.current;
    if (busy || !form) return;
    const id = request.id;
    if (action === "reject") {
      void decide(
        action,
        () => desktopCall("DecideProjectSecrets", { id, action }),
        () => form.reset(),
      );
      return;
    }
    if (!form.reportValidity()) return;
    const data = new FormData(form);
    const missing = items.filter((i) => !saved.has(i.key));
    const files = missing.filter((i) => isSecretFile(i.type)).map((i) => i.key);
    const values = Object.fromEntries(
      missing.filter((i) => !isSecretFile(i.type) && i.type !== "account_password").map((i) => [i.key, String(data.get(i.key) ?? "")]),
    );
    const credentials = Object.fromEntries(missing.filter(i => i.type === "account_password").map(i => [i.key, {
      username: String(data.get(`${i.key}.username`) ?? ""),
      password: String(data.get(`${i.key}.password`) ?? ""),
    }]));
    void decide(
      action,
      () => desktopCall("DecideProjectSecrets", { id, action, files, values, credentials }),
      () => form.reset(),
    );
  }

  return (
    <>
      <form
        className="project-secret-card"
        ref={formRef}
        autoComplete="off"
        onSubmit={(e) => e.preventDefault()}
        aria-label={local ? t("创建机密", "Create secrets") : t("机密写入", "Secret writes")}
      >
        <div className="dialog-body access-review">
          <section className="access-target">
            <h3>{t("申请信息", "Request details")}</h3>
            <dl className="approval-facts">
              <dt>{t("发起方", "Caller")}</dt><dd><AICaller caller={request.caller} /></dd>
              <dt>{t("所属项目", "Project")}</dt><dd className="access-pair">{workspace?.name ?? request.workspace}</dd>
              <dt>{t("环境", "Environment")}</dt><dd className="access-pair">{request.environment}</dd>
              {!local && <><dt>{t("目标主机", "Target host")}</dt>
              <dd className="approval-host">
                {host?.name ?? request.host}
                {host?.production && <span className="approval-prod">{t("生产主机", "Production")}</span>}
              </dd></>}
              {host && (
                <>
                  <dt>{t("连接地址", "Connection")}</dt><dd><code>{host.user}@{host.address}:{host.port}</code></dd>
                  {host.fingerprint && (
                    <>
                      <dt>{t("SSH 指纹", "SSH fingerprint")}</dt><dd><code>{host.fingerprint}</code></dd>
                    </>
                  )}
                </>
              )}
            </dl>
          </section>
          <section className="access-fields">
            <h3>
              {t("机密内容", "Secrets")}
              <span>{t("{n} 项", items.length === 1 ? "{n} item" : "{n} items", { n: items.length })}</span>
            </h3>
            {items.map((item) => (
              <div className="access-item" key={item.key}>
                <strong className="mono">{item.key}</strong> · {secretKinds(t)[item.type]}
                {item.purpose && <p>{item.purpose}</p>}
                {!local && <dl className="approval-facts">
                  <dt>{t("写入文件", "Target file")}</dt><dd><code>{item.target.path}</code></dd>
                  {item.target.field ? (
                    <>
                      <dt>{t("目标字段", "Field")}</dt><dd><code>{item.target.field}</code></dd>
                    </>
                  ) : (
                    <>
                      <dt>{t("写入方式", "Write mode")}</dt><dd>{t("替换整个文件", "Replace entire file")}</dd>
                    </>
                  )}
                </dl>}
                {saved.has(item.key) ? (
                  <span className="approval-result">{t("已保存", "Saved")}</span>
                ) : isSecretFile(item.type) ? (
                  <span className="muted">{t("确认时选择文件", "Choose file on confirmation")}</span>
                ) : item.type === "account_password" ? (
                  <AccountPasswordFields name={item.key} disabled={busy} />
                ) : (
                  <label className="access-input">
                    {t("机密值", "Secret value")}
                    <Input
                      disabled={busy}
                      name={item.key}
                      type="password"
                      required
                      autoComplete="new-password"
                      spellCheck={false}
                      aria-label={item.key}
                      placeholder={t("请输入机密值", "Enter secret value")}
                    />
                  </label>
                )}
              </div>
            ))}
          </section>
        </div>
        <div className={host?.production ? "access-note production" : "access-note"}>
          <Icon name="info" />
          {local ? <div>{t("仅在本机加密保存，不连接服务器，也不授予 AI 使用权限。", "Encrypted locally. No server connection or AI usage grant.")}</div> : <div>
            <strong>{t("授权说明", "Write permissions")}</strong>
            <span>{t("仅保存不会授予 AI 写入权限。", "Saving alone grants no write access. ")}</span>
            <span>{t("允许后，AI 可按主机策略重复写入上述位置。", "Once allowed, AI can write to these targets repeatedly under the host policy.")}</span>
            <div>{t("有权限的服务器账户可读取已写入的内容。", "Server accounts with access can read the deployed content.")}</div>
          </div>}
        </div>
      </form>
      <div className="dialog-foot approval-actions">
        {error && <div role="alert">{error}</div>}
        <Button
          variant="danger" className="approval-deny"
          loading={state.pending === "reject"} disabled={busy}
          onClick={() => respond("reject")}
        >
          {t("拒绝", "Reject")}
        </Button>
        <Button variant={local ? "primary" : "secondary"} loading={state.pending === "save"} disabled={busy || !workspace} onClick={() => respond("save")}>
          {local ? t("填写并保存", "Save secrets") : t("仅保存", "Save only")}
        </Button>
        {!local && <Button
          variant="primary"
          loading={state.pending === "allow"} disabled={busy || !host || !workspace}
          onClick={() => respond("allow")}
        >
          {t("保存并允许写入", "Save and allow writes")}
        </Button>}
      </div>
    </>
  );
}
