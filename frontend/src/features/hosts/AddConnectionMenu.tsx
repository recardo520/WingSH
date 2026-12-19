import type { ReactElement } from "react";
import { useI18n } from "../../shared/i18n";
import { ActionMenu } from "../../shared/ui/ActionMenu";

export function AddConnectionMenu({
  children,
  onAdd,
}: {
  children: ReactElement;
  onAdd: (kind: "ssh" | "kube") => void;
}) {
  const { t } = useI18n();
  return (
    <ActionMenu
      label={t("选择连接类型", "Choose connection type")}
      trigger={children}
      items={[
        { label: t("SSH 服务器", "SSH server"), icon: "server", onSelect: () => onAdd("ssh") },
        { label: t("Kubernetes 集群", "Kubernetes cluster"), icon: "cluster", onSelect: () => onAdd("kube") },
      ]}
    />
  );
}
