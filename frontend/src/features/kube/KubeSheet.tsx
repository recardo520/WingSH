import { useCoreActions } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/tabsStore";
import { useState } from "react";
import { desktopCall, errorText, type Workspace } from "../../api";
import type {
  protocol_KubePreview as Preview,
  protocol_KubeSource as Source,
} from "../../api/desktopContract";
import { Modal } from "../../shared/ui/Modal";
import { useI18n } from "../../shared/i18n";
import "./kube.css";

type Props = {
  workspaces: Workspace[];
  active: string;
  close: () => void;
};
type FileRole = "ca" | "cert" | "key";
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
  const [name, setName] = useState("");
  const [scope, setScope] = useState("");
  const [read, setRead] = useState("deny");
  const [scale, setScale] = useState(false);
  const [terminal, setTerminal] = useState(false);
  const [logs, setLogs] = useState("deny");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const context = (verified ?? preview)?.contexts?.find((c) => c.name === name);
  const fileLabels = {
    ca: t("CA 证书", "CA certificate"),
    cert: t("客户端证书", "Client certificate"),
    key: t("客户端私钥", "Client private key"),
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
    setFiles({});
    setError("");
    setScope("");
    setRead("deny");
    setLogs("deny");
    setScale(false);
    setTerminal(false);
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
    if (!preview || !context || context.blocked) return;
    const saved = await desktopCall(
      "ImportKube",
      verified ? source(files) : { path },
      (verified ?? preview).digest,
      {
        id: "",
        workspace_id: workspace,
        context: name,
        namespaces: scope.trim().split(/[\s,，]+/),
        read_policy: read,
        log_policy: logs,
        scale_enabled: scale,
        terminal_enabled: terminal,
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
        <select className="native-input" value={value} onChange={(e) => set(e.target.value)}>
          <option value="deny">{t("禁止", "Deny")}</option>
          <option value="confirm">{t("逐次审批", "Ask each time")}</option>
          <option value="auto">{t("自动允许", "Allow automatically")}</option>
        </select>
      </label>
    );
  }
  const reasons: Record<string, string> = {
    unsafe_server: t(
      "仅支持 HTTPS 根地址、严格 TLS 校验，不允许代理或覆盖服务器名称。",
      "Requires an HTTPS origin and verified TLS, without proxy or name overrides.",
    ),
    unsupported_auth: t(
      "不支持认证插件、外部 Token 文件、身份模拟或混合凭据。",
      "Authentication plugins, token files, impersonation and mixed credentials are unsupported.",
    ),
    external_files: t(
      "请手动选择所需的 PEM 文件。不会自动读取配置中引用的路径。",
      "Select the required PEM files. Referenced paths are never opened automatically.",
    ),
    invalid_ca: t("CA 证书无效。", "Invalid CA certificate."),
    invalid_certificate: t(
      "客户端证书与私钥缺失、无效或不匹配。",
      "The client certificate or key is missing, invalid or mismatched.",
    ),
  };
  const canSave = selected && context && !context.blocked;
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
              <select
                className="native-input"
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
              </select>
            </label>
            <div className="kube-file">
              <span>Kubeconfig</span>
              <button
                disabled={busy || !selected}
                className="btn"
                title={path || undefined}
                aria-label={path ? t("更换 Kubeconfig 文件", "Replace Kubeconfig file") : undefined}
                onClick={() => void perform(pick)}
              >
                {path
                  ? t("更换文件 · {file}", "Replace · {file}", { file: path.split(/[\\/]/).pop() ?? path })
                  : t("导入 Kubeconfig…", "Import Kubeconfig…")}
              </button>
            </div>
          </div>
          {!selected ? (
            <p role="alert">{t("请先创建或选择项目。", "Create or select a workspace first.")}</p>
          ) : !preview ? (
            <p className="footnote">
              {t(
                "只导入选定的 Context，不执行认证插件。",
                "Only the selected context is imported. Credential plugins never run.",
              )}
            </p>
          ) : (
            <fieldset className="kube-stack" disabled={busy}>
              <label>
                Context
                <select className="native-input" value={name} onChange={(e) => choose(e.target.value)}>
                  {preview.contexts?.map((c) => (
                    <option key={c.name}>{c.name}</option>
                  ))}
                </select>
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
                          <button
                            type="button"
                            className="btn sm"
                            onClick={() => void perform(() => selectFile(role))}
                          >
                            {fileLabels[role]}…
                          </button>
                          <span title={files[role]}>
                            {files[role]?.split(/[\\/]/).pop() || t("未选择", "Not selected")}
                          </span>
                        </div>
                      ))}
                    </div>
                  )}
                  {context.blocked ? (
                    context.blocked !== "external_files" && (
                      <p className="msg-error">{reasons[context.blocked] ?? context.blocked}</p>
                    )
                  ) : (
                    <>
                      <h3>{t("访问权限", "Access permissions")}</h3>
                      <label>
                        {t("授权命名空间（逗号分隔）", "Allowed namespaces (comma separated)")}
                        <input
                          className="native-input"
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
                        <label>
                          {t("Deployment 扩缩容", "Deployment scaling")}
                          <select
                            className="native-input"
                            value={String(scale)}
                            onChange={(e) => setScale(e.target.value === "true")}
                          >
                            <option value="false">{t("关闭", "Off")}</option>
                            <option value="true">{t("逐次审批", "Ask each time")}</option>
                          </select>
                        </label>
                        <label>
                          {t("Pod 终端", "Pod terminal")}
                          <select
                            className="native-input"
                            value={String(terminal)}
                            onChange={(e) => setTerminal(e.target.value === "true")}
                          >
                            <option value="false">{t("关闭", "Off")}</option>
                            <option value="true">
                              {t("会话与输入分别审批", "Review session and input separately")}
                            </option>
                          </select>
                        </label>
                      </div>
                      {terminal && (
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
          <button className="btn" disabled={busy} onClick={close}>
            {t("取消", "Cancel")}
          </button>
          {canSave && !scope.trim() && (
            <span className="footnote dialog-foot-left">
              {t("请填写授权命名空间", "Enter allowed namespaces")}
            </span>
          )}
          {canSave && (
            <button
              className="btn primary"
              disabled={busy || !scope.trim()}
              onClick={() => void perform(save)}
            >
              {t("确认并保存", "Confirm and save")}
            </button>
          )}
        </div>
      </div>
    </Modal>
  );
}
