import { Icon } from "../shared/ui/Icon";
import { useI18n } from "../shared/i18n";

import { useSessionInspector, type SessionInspectorProps } from "./useSessionInspector";
import { InspectorConnection } from "./InspectorConnection";
import { InspectorTerminal } from "./InspectorTerminal";
import { InspectorPolicy } from "./InspectorPolicy";
import { InspectorPrivacy } from "./InspectorPrivacy";
import { InspectorRecentJobs } from "./InspectorRecentJobs";

export function SessionInspector(props: SessionInspectorProps) {
  const { t } = useI18n();
  const model = useSessionInspector();
  const {
    activeHost,
    setDockMode,
  } = model;
  if (!activeHost) {
    return (
      <>
        <div className="dock-head">
          <span className="dock-title">{t("检查器", "Inspector")}</span>
          <button
            type="button"
            className="tb-icon"
            aria-label={t("关闭检查器", "Close inspector")}
            onClick={() => setDockMode(null)}
          >
            <Icon name="close" />
          </button>
        </div>
        <div className="empty-state">
          <h2>{t("未选中主机", "No host selected")}</h2>
          <p>{t("在左侧选择任意主机即可查看连接、权限与安全配置。", "Select any host on the left to inspect its connections, permissions, and security settings.")}</p>
        </div>
      </>
    );
  }

  return (
    <>
      <div className="dock-head">
        <span className="dock-title" title={activeHost.name}>
          {t("检查器 · {name}", "Inspector · {name}", { name: activeHost.name })}
        </span>
        <button
          type="button"
          className="tb-icon"
          aria-label={t("关闭检查器", "Close inspector")}
          onClick={() => setDockMode(null)}
        >
          <Icon name="close" />
        </button>
      </div>

      <div className="dock-scroll">
        <InspectorConnection model={{ ...model, activeHost, ...props }} />

        <InspectorTerminal model={{ ...model, activeHost, ...props }} />

        <InspectorPolicy model={{ ...model, activeHost, ...props }} />

        <InspectorPrivacy model={{ ...model, activeHost, ...props }} />

        <InspectorRecentJobs model={{ ...model, activeHost, ...props }} />

      </div>
    </>
  );
}
