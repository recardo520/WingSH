import { Button } from "../../shared/ui/Controls";
import { useState } from "react";
import { desktopCall, errorText, labels } from "../../api";
import type { protocol_KubeBinding as Binding } from "../../api/desktopContract";
import { useCoreActions, useCoreDataStore } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/tabsStore";
import { ActionMenu } from "../../shared/ui/ActionMenu";
import { Modal } from "../../shared/patterns/Modal";
import { useI18n } from "../../shared/i18n";

export function KubeConnection({ binding: b }: { binding: Binding }) {
  const { t } = useI18n();
  const project = useCoreDataStore((s) => s.snapshot?.workspaces.find((w) => w.id === b.workspace_id)?.name);
  const closeCluster = useNavigationStore((s) => s.closeCluster);
  const { refresh } = useCoreActions();
  const [view, setView] = useState<"info" | "remove">();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const info = t("连接详情", "Connection details");
  const remove = t("移除连接", "Remove connection");
  function close() {
    setView(undefined);
    setError("");
  }
  async function unbind() {
    setBusy(true);
    try {
      await desktopCall("RemoveKube", b.workspace_id, b.id);
      close();
      closeCluster(b.id);
      await refresh();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <ActionMenu
        label={t("集群操作", "Cluster actions")}
        items={[
          { label: info, icon: "info", onSelect: () => setView("info") },
          { label: remove, icon: "trash", onSelect: () => setView("remove") },
        ]}
      />
      {view && (
        <Modal
          title={view === "remove" ? t("移除集群连接", "Remove cluster connection") : info}
          busy={busy}
          close={close}
        >
          <div className="dialog-body kube-stack">
            <dl className="kube-facts">
              <dt>{t("项目", "Workspace")}</dt>
              <dd>{project}</dd>
              <dt>Context</dt>
              <dd>{b.context}</dd>
              <dt>{t("连接 ID", "Connection ID")}</dt>
              <dd>
                <code>{b.id}</code>
              </dd>
              <dt>{t("命名空间", "Namespaces")}</dt>
              <dd>{b.namespaces?.join(", ")}</dd>
              {view === "info" && (
                <>
                  <dt>{t("AI 资源查询", "AI resource queries")}</dt>
                  <dd>{labels[b.read_policy]}</dd>
                  <dt>{t("AI 容器日志", "AI container logs")}</dt>
                  <dd>{labels[b.log_policy]}</dd>
                  <dt>{t("扩缩容", "Scaling")}</dt>
                  <dd>{labels[b.scale_policy]}</dd>
                  <dt>{t("Pod 终端", "Pod terminal")}</dt>
                  <dd>
                    {labels[b.terminal_policy]}
                  </dd>
                  <dt>{t("通用资源变更", "Resource mutations")}</dt>
                  <dd>{labels[b.mutation_policy ?? "deny"]}</dd>
                  <dt>{t("额外资源范围", "Additional resources")}</dt>
                  <dd>{b.resources?.join(", ") || "—"}</dd>
                </>
              )}
            </dl>
            {view === "remove" && (
              <p className="msg-error">
                {t(
                  "将终止此连接的全部会话并移除本地凭据，不会删除集群资源。",
                  "Ends all sessions for this binding and removes local credentials. Cluster resources are not deleted.",
                )}
              </p>
            )}
            {error && (
              <p role="alert" className="msg-error">
                {error}
              </p>
            )}
          </div>
          <div className="dialog-foot">
            <Button disabled={busy} onClick={close}>
              {view === "remove" ? t("取消", "Cancel") : t("关闭", "Close")}
            </Button>
            {view === "remove" && (
              <Button variant="danger" disabled={busy} onClick={() => void unbind()}>
                {t("确认移除", "Confirm removal")}
              </Button>
            )}
          </div>
        </Modal>
      )}
    </>
  );
}
