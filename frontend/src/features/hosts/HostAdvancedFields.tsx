import { translateBackendText, useI18n } from "../../shared/i18n";
import { Icon } from "../../shared/ui/Icon";

import type { HostFormModel } from "./useHostForm";

type HostAdvancedFieldsProps = {
  model: Pick<HostFormModel,
    | "workspaceIDs"
    | "setWorkspaceIDs"
    | "busy"
    | "channelBudget"
    | "setChannelBudget"
    | "khPath"
    | "setKhPath"
    | "khFingerprint"
    | "setKhFingerprint"
    | "khBusy"
    | "khStatus"
    | "khError"
    | "picking"
    | "pickFile"
    | "importKnownHost"
    | "advancedSummary"
    | "initial"
    | "workspaces"
  >;
};

export function HostAdvancedFields({ model }: HostAdvancedFieldsProps) {
  const { t, locale } = useI18n();
  const {
    workspaceIDs,
    setWorkspaceIDs,
    busy,
    channelBudget,
    setChannelBudget,
    khPath,
    setKhPath,
    khFingerprint,
    setKhFingerprint,
    khBusy,
    khStatus,
    khError,
    picking,
    pickFile,
    importKnownHost,
    advancedSummary,
    initial,
    workspaces,
  } = model;
  return (
    <section className="host-section">
      {workspaces.length > 0 && (
        <>
          <div className="host-section-head">
            <span className="host-section-title">
              {t("所属项目", "Workspaces")}
              <span className="host-section-count">
                {t("（已选 {count}）", " ({count} selected)", { count: workspaceIDs.length })}
              </span>
            </span>
          </div>
          <div className="host-ws-chips">
            {workspaces.map((w) => {
              const selected = workspaceIDs.includes(w.id);
              return (
                <label
                  key={w.id}
                  className={`host-ws-chip ${selected ? "selected" : ""} ${busy ? "disabled" : ""}`}
                >
                  <input
                    type="checkbox"
                    className="sr-only"
                    disabled={busy}
                    checked={selected}
                    onChange={(e) =>
                      setWorkspaceIDs((ids) =>
                        e.target.checked
                          ? [...ids, w.id]
                          : ids.filter((id) => id !== w.id),
                      )
                    }
                  />
                  {selected && <Icon name="check" className="sm" />}
                  <span>{w.name}</span>
                </label>
              );
            })}
          </div>
        </>
      )}

      <details className="disclosure host-compact-disclosure">
        <summary>
          <span>{t("高级 SSH 选项", "Advanced SSH options")}</span>
          <span className="host-disclosure-meta">
            <span>{advancedSummary}</span>
            <Icon name="chevron" className="sm" />
          </span>
        </summary>
        <div className="disclosure-body host-disclosure-body-stack">
          <div className="field">
            <label>{t("最大并发通道数（2–64）", "Max concurrent channels (2–64)")}</label>
            <input
              className="no-spin"
              name="channel_budget"
              type="number"
              min="2"
              max="64"
              value={channelBudget}
              onChange={(e) => setChannelBudget(e.target.value)}
              placeholder={t("默认 6（同时打开的终端和命令数）", "Default 6 (simultaneous terminals and commands)")}
            />
            <p className="footnote">
              {t(
                "默认 6；决定单条 SSH 连接上同时打开的终端、命令与文件传输通道上限。",
                "Default 6. Controls the maximum concurrent terminals, commands, and file transfers on a single SSH connection.",
              )}
            </p>
          </div>
        </div>
      </details>

      {initial && (
        <details
          className="disclosure host-compact-disclosure"
          data-ignore-dirty="true"
        >
          <summary>
            <span>{t("从 known_hosts 导入主机指纹", "Import host fingerprint from known_hosts")}</span>
            <Icon name="chevron" className="sm" />
          </summary>
          <div className="disclosure-body host-disclosure-body-stack">
            {initial.fingerprint && (
              <p className="footnote">
                {t("当前已信任指纹：", "Currently trusted fingerprint: ")}
                <code>{initial.fingerprint}</code>
              </p>
            )}
            <div className="field">
              <label>{t("known_hosts 文件路径（只读导入）", "known_hosts file path (read-only import)")}</label>
              <div className="input-with-btn">
                <input
                  value={khPath}
                  disabled={busy || khBusy || picking !== ""}
                  onChange={(e) => setKhPath(e.target.value)}
                  placeholder="/Users/you/.ssh/known_hosts"
                />
                <button
                  type="button"
                  className="btn"
                  disabled={busy || khBusy || picking !== ""}
                  onClick={() => void pickFile("known_hosts")}
                >
                  {picking === "known_hosts"
                    ? t("选择中…", "Choosing…")
                    : t("选择文件…", "Choose file…")}
                </button>
              </div>
            </div>
            <div className="field">
              <label>{t("目标公钥 SHA256 指纹", "Target public key SHA256 fingerprint")}</label>
              <input
                value={khFingerprint}
                disabled={busy || khBusy || picking !== ""}
                onChange={(e) => setKhFingerprint(e.target.value)}
                placeholder="SHA256:..."
              />
            </div>
            <div className="inline-actions">
              <button
                type="button"
                className="btn sm"
                disabled={busy || khBusy || picking !== ""}
                onClick={() => void importKnownHost()}
              >
                {khBusy ? t("导入中…", "Importing…") : t("导入并锁定指纹", "Import & Pin Fingerprint")}
              </button>
            </div>
            {khStatus && (
              <p
                className="msg-success"
                role="status"
                style={{ margin: 0 }}
              >
                {khStatus}
              </p>
            )}
            {khError && (
              <p
                className="msg-error"
                role="alert"
                style={{ margin: 0 }}
              >
                {translateBackendText(khError, locale)}
              </p>
            )}
            <p className="footnote">
              {t(
                "仅从所选 known_hosts 文件只读复制单条匹配公钥到应用信任库，导入前需先关闭使用该主机的连接和任务。",
                "Copies a single matching public key (read-only) from the selected known_hosts file into WingSH trust storage. Close active connections and tasks for this host before importing.",
              )}
            </p>
          </div>
        </details>
      )}

      {initial && (
        <p className="footnote">
          {t(
            "修改名称、AI 策略与高级选项会立即生效；修改地址、端口、用户、认证方式或跳板机需先断开当前连接。",
            "Changes to name, AI policy, and advanced options take effect immediately. Changing address, port, user, authentication, or jump host requires disconnecting first.",
          )}
        </p>
      )}
    </section>
  );
}
