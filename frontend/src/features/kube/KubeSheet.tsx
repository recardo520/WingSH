import { Button, Checkbox, Input, Select } from "../../shared/ui/Controls";
import { useCoreActions } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/tabsStore";
import { useState } from "react";
import { desktopCall, errorText, type Workspace } from "../../api";
import type {
  protocol_KubePreview as Preview,
  protocol_KubeSource as Source,
} from "../../api/desktopContract";
import { Modal } from "../../shared/patterns/Modal";
import { useI18n } from "../../shared/i18n";

type Props = {
  workspaces: Workspace[];
  active: string;
  close: () => void;
};
type FileRole = "ca" | "cert" | "key" | "token";
type FileSelection = Partial<Record<FileRole, string>>;

export function KubeSheet({ workspaces, active, close }: Props) {
  const [workspace, setWorkspace] = useState(active || workspaces[0]?.id || "");
  const selected = workspaces.some((w) => w.id === workspace);
  const { t } = useI18n();
  const { refresh } = useCoreActions();
  const openCluster = useNavigationStore((s) => s.openCluster);
  const [path, setPath] = useState("");
  const [preview, setPreview] = useState<Preview>();
  const [files, setFiles] = useState<FileSelection>({});
  const [verified, setVerified] = useState<Preview>();
  const [trustExec, setTrustExec] = useState(false);
  const [name, setName] = useState("");
  const [scope, setScope] = useState("");
  const [read, setRead] = useState("deny");
  const [scale, setScale] = useState("deny");
  const [terminal, setTerminal] = useState("deny");
  const [mutation, setMutation] = useState("deny");
  const [resources, setResources] = useState("");
  const [logs, setLogs] = useState("deny");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const context = (verified ?? preview)?.contexts?.find((c) => c.name === name);
  const fileLabels = {
    ca: t("CA 证书", "CA certificate"),
    cert: t("客户端证书", "Client certificate"),
    key: t("客户端私钥", "Client private key"),
    token: t("Token 文件", "Token file"),
  };
  const roles = (Object.keys(fileLabels) as FileRole[]).filter((role) => context?.files?.includes(role));
  function source(selection: FileSelection): Source {
    return { path, context: name, config_digest: preview?.digest, ...selection };
  }
  async function selectFile(role: FileRole) {
    const file = await desktopCall("PickSSHFile", `kube_${role}`, files[role] || path);
    if (!file) return;
    const next = { ...files, [role]: file };
    choose(name);
    setFiles(next);
    if (roles.every((r) => next[r])) {
      setVerified(await desktopCall("PreviewKube", source(next)));
    }
  }
  async function perform(fn: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      const why = errorText(e);
      const messages: Record<string, string> = {
        "Cannot read selected Kubernetes certificate or key": t(
          "无法读取所选文件。请选择 PEM 格式的证书或私钥，证书中不能包含私钥。",
          "Choose readable PEM certificates and a private key. Certificate files must not contain keys.",
        ),
        "Kubeconfig changed; select it again": t("Kubeconfig 已变化，请重新选择。", why),
        "Unsupported or changed context; review Kubeconfig again": t(
          "配置或证书已变化，请重新导入并核对。",
          "Configuration or certificate changed. Import and review it again.",
        ),
        "Invalid or unsupported Kubeconfig (single v1 Config, max 1 MiB)": t(
          "请选择有效的 Kubeconfig 文件（单个 v1 Config，最大 1 MiB）。",
          why,
        ),
      };
      setError(messages[why] ?? why);
    } finally {
      setBusy(false);
    }
  }
  function choose(value: string) {
    setName(value);
    setVerified(undefined);
    setTrustExec(false);
    setFiles({});
    setError("");
    setScope("");
    setRead("deny");
    setLogs("deny");
    setScale("deny");
    setTerminal("deny");
    setMutation("deny");
    setResources("");
  }
  async function pick() {
    const file = await desktopCall("PickSSHFile", "kubeconfig", path);
    if (!file) return;
    setPreview(undefined);
    setPath("");
    choose("");
    const data = await desktopCall("PreviewKube", { path: file });
    setPath(file);
    setPreview(data);
    choose(data.contexts?.[0]?.name ?? "");
  }
  async function save() {
    if (!preview || !context || !canSave) return;
    const saved = await desktopCall(
      "ImportKube",
      verified ? { ...source(files), trust_exec: trustExec, exec_review: trustExec ? context.exec?.digest : undefined } : { path },
      (verified ?? preview).digest,
      {
        id: "",
        workspace_id: workspace,
        context: name,
        namespaces: scope.trim().split(/[\s,，]+/),
        read_policy: read,
        log_policy: logs,
        scale_policy: scale,
        terminal_policy: terminal,
        mutation_policy: mutation,
        resources: resources.trim() ? resources.trim().split(/[\s,，]+/) : [],
      },
    );
    setPreview(undefined);
    choose("");
    setPath("");
    const current = await refresh();
    if (!current?.kube_bindings?.some((b) => b.id === saved.id)) {
      setError(t("连接已保存，刷新项目列表失败。", "Connection saved. Could not refresh the project list."));
      return;
    }
    openCluster(saved.id);
    close();
  }
  function policy(label: string, value: string, set: (s: string) => void) {
    return (
      <label>
        {label}
        <Select value={value} onChange={(e) => set(e.target.value)}>
          <option value="deny">{t("禁止", "Deny")}</option>
          <option value="confirm">{t("逐次审批", "Ask each time")}</option>
          <option value="auto">{t("自动允许", "Allow automatically")}</option>
        </Select>
      </label>
    );
  }
  const reasons: Record<string, string> = {
    unsafe_server: t(
      "仅支持 HTTPS 根地址、严格 TLS 校验，不允许代理或覆盖服务器名称。",
      "Requires an HTTPS origin and verified TLS, without proxy or name overrides.",
    ),
    unsupported_auth: t(
      "不支持身份模拟、旧认证提供方或混合凭据。",
      "Impersonation, legacy authentication providers and mixed credentials are unsupported.",
    ),
    external_files: t(
      "请手动选择所需证书、私钥或 Token 文件。不会自动读取配置中引用的路径。",
      "Select the required certificate, key or token files. Referenced paths are never opened automatically.",
    ),
    auth_review: t("请核对并信任认证程序。保存和预览不会运行程序。", "Review and trust the authentication program. Preview and save never run it."),
    exec_unavailable: t("认证程序不可用，或需要交互输入。请先在本机安装并完成登录。", "Authentication program unavailable or requires interactive input. Install it and complete provider login locally."),
    invalid_ca: t("CA 证书无效。", "Invalid CA certificate."),
    invalid_certificate: t(
      "客户端证书与私钥缺失、无效或不匹配。",
      "The client certificate or key is missing, invalid or mismatched.",
    ),
  };
  const canSave = selected && context && (!context.blocked || context.blocked === "auth_review" && verified && trustExec);
  return (
    <Modal
      title={t("添加 Kubernetes 集群", "Add Kubernetes cluster")}
      className="kube-import"
      busy={busy}
      close={close}
    >
      <div className="kube-sheet">
        <div className="dialog-body kube-stack">
          <div className="kube-columns">
            <label>
              {t("所属项目", "Workspace")}
              <Select
                disabled={busy || !workspaces.length}
                value={workspace}
                onChange={(e) => {
                  setWorkspace(e.target.value);
                  choose(name);
                }}
              >
                {workspaces.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                  </option>
                ))}
              </Select>
            </label>
            <div className="kube-file">
              <span>Kubeconfig</span>
              <Button
                disabled={busy || !selected}
                title={path || undefined}
                aria-label={path ? t("更换 Kubeconfig 文件", "Replace Kubeconfig file") : undefined}
                onClick={() => void perform(pick)}
              >
                {path
                  ? t("更换文件 · {file}", "Replace · {file}", { file: path.split(/[\\/]/).pop() ?? path })
                  : t("导入 Kubeconfig…", "Import Kubeconfig…")}
              </Button>
            </div>
          </div>
          {!selected ? (
            <p role="alert">{t("请先创建或选择项目。", "Create or select a workspace first.")}</p>
          ) : !preview ? (
            <p className="footnote">
              {t(
                "预览和保存只处理选定配置。受信认证程序会在后续访问集群时运行。",
                "Preview and save process the selected configuration. Trusted authentication programs run when accessing the cluster.",
              )}
            </p>
          ) : (
            <fieldset className="kube-stack" disabled={busy}>
              <label>
                Context
                <Select value={name} onChange={(e) => choose(e.target.value)}>
                  {preview.contexts?.map((c) => (
                    <option key={c.name}>{c.name}</option>
                  ))}
                </Select>
              </label>
              {context && (
                <>
                  <h3>{t("集群身份", "Cluster identity")}</h3>
                  <dl className="kube-facts">
                    <dt>{t("集群", "Cluster")}</dt>
                    <dd>{context.cluster}</dd>
                    <dt>API Server</dt>
                    <dd>
                      <code>{context.server}</code>
                    </dd>
                    <dt>{t("用户", "User")}</dt>
                    <dd>{context.user}</dd>
                    <dt>{t("认证方式", "Authentication")}</dt>
                    <dd>
                      {context.auth === "certificate"
                        ? t("客户端证书", "Client certificate")
                        : context.auth === "token"
                          ? "Token"
                          : context.auth}
                    </dd>
                    {context.ca && (
                      <>
                        <dt>CA</dt>
                        <dd>
                          <code>{context.ca}</code>
                        </dd>
                      </>
                    )}
                    {context.client_fingerprint && (
                      <>
                        <dt>{t("证书指纹", "Fingerprint")}</dt>
                        <dd>
                          <code>SHA-256 · {context.client_fingerprint}</code>
                        </dd>
                      </>
                    )}
                    <dt>{t("默认命名空间", "Default namespace")}</dt>
                    <dd>{context.namespace}</dd>
                  </dl>
                  {roles.length > 0 && (
                    <div className="kube-files">
                      {!verified && <p className="footnote">{reasons.external_files}</p>}
                      {roles.map((role) => (
                        <div key={role}>
                          <Button
                            size="sm"
                            onClick={() => void perform(() => selectFile(role))}
                          >
                            {fileLabels[role]}…
                          </Button>
                          <span title={files[role]}>
                            {files[role]?.split(/[\\/]/).pop() || t("未选择", "Not selected")}
                          </span>
                        </div>
                      ))}
                    </div>
                  )}
                  {context.exec && (
                    <div className="kube-stack">
                      <h3>{t("认证程序", "Authentication program")}</h3>
                      <code>{context.exec.program}</code>
                      <pre>{JSON.stringify(context.exec.args ?? [])}</pre>
                      <p className="footnote">{t("程序会以当前桌面用户运行，能访问本机文件和网络。仅信任已核实来源的程序和参数。", "The program runs as the desktop user with local file and network access. Trust only a verified program and arguments.")}</p>
                      {!verified ? (
                        <Button disabled={!roles.every(role => files[role])} onClick={() => void perform(async () => setVerified(await desktopCall("PreviewKube", source(files))))}>
                          {t("核对选定配置", "Review selected configuration")}
                        </Button>
                      ) : (
                        <label><Checkbox checked={trustExec} onChange={e => setTrustExec(e.target.checked)} />{t("信任上述认证程序和参数", "Trust this authentication program and arguments")}</label>
                      )}
                    </div>
                  )}
                  {context.blocked && context.blocked !== "auth_review" ? (
                    context.blocked !== "external_files" && (
                      <p className="msg-error">{reasons[context.blocked] ?? context.blocked}</p>
                    )
                  ) : (
                    <>
                      <h3>{t("访问权限", "Access permissions")}</h3>
                      <label>
                        {t("授权命名空间（逗号分隔）", "Allowed namespaces (comma separated)")}
                        <Input
                          value={scope}
                          required
                          placeholder={t("请输入允许访问的命名空间", "Enter allowed namespaces")}
                          onChange={(e) => setScope(e.target.value)}
                        />
                      </label>
                      <div className="kube-columns">
                        {policy(t("AI 资源查询", "AI summaries"), read, setRead)}
                        {policy(t("AI 容器日志", "AI container logs"), logs, setLogs)}
                      </div>
                      <div className="kube-columns">
                        {policy(t("Deployment 扩缩容", "Deployment scaling"), scale, setScale)}
                        {policy(t("Pod 终端", "Pod terminal"), terminal, setTerminal)}
                        {policy(t("通用资源变更", "Resource mutations"), mutation, setMutation)}
                      </div>
                      <label>
                        {t("额外资源范围", "Additional resource scope")}
                        <Input value={resources} onChange={e => setResources(e.target.value)} placeholder="configmaps, jobs.batch, ingresses.networking.k8s.io" />
                        <span className="footnote">{t("仅授权上述命名空间内的具体资源类型，留空保留原有查询范围。", "Authorize specific resource types in the selected namespaces. Leave empty to retain the existing query scope.")}</span>
                      </label>
                      {terminal !== "deny" && (
                        <p className="msg-error">
                          {t(
                            "终端可以执行任意容器命令并访问挂载的凭据，仅对可信工作负载启用。",
                            "Pod shells can run arbitrary commands and access mounted credentials. Enable only for trusted workloads.",
                          )}
                        </p>
                      )}
                      <p className="footnote">
                        {t(
                          "请核对 API 地址、CA 和身份。保存只在本机加密，不联网。",
                          "Verify the API endpoint, CA and identity. Saving is local and offline.",
                        )}
                      </p>
                    </>
                  )}
                </>
              )}
            </fieldset>
          )}
        </div>
        {error && (
          <div role="alert" className="msg-error kube-import-error">
            {error}
          </div>
        )}
        <div className="dialog-foot">
          <Button disabled={busy} onClick={close}>
            {t("取消", "Cancel")}
          </Button>
          {canSave && !scope.trim() && (
            <span className="footnote dialog-foot-left">
              {t("请填写授权命名空间", "Enter allowed namespaces")}
            </span>
          )}
          {canSave && (
            <Button
              variant="primary"
              disabled={busy || !scope.trim()}
              onClick={() => void perform(save)}
            >
              {t("确认并保存", "Confirm and save")}
            </Button>
          )}
        </div>
      </div>
    </Modal>
  );
}
