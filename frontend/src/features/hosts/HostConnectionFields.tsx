import { authMethodLabel } from "../../api";
import { useI18n } from "../../shared/i18n";

import type { HostFormModel } from "./useHostForm";

type HostConnectionFieldsProps = {
  model: Pick<HostFormModel,
    | "targetName"
    | "setTargetName"
    | "address"
    | "setAddress"
    | "addressPasteNote"
    | "setAddressPasteNote"
    | "trySmartAddressPaste"
    | "port"
    | "setPort"
    | "busy"
    | "setDirty"
    | "setConfirmDiscard"
    | "jumpHostID"
    | "setJumpHostID"
    | "connectionMode"
    | "setConnectionMode"
    | "dependentHosts"
    | "isUsedAsJump"
    | "jumpCandidates"
    | "showConnectionMode"
    | "selectedJumpHost"
    | "viaJump"
  >;
};

export function HostConnectionFields({ model }: HostConnectionFieldsProps) {
  const { t, isEn } = useI18n();
  const {
    targetName,
    setTargetName,
    address,
    setAddress,
    addressPasteNote,
    setAddressPasteNote,
    trySmartAddressPaste,
    port,
    setPort,
    busy,
    setDirty,
    setConfirmDiscard,
    jumpHostID,
    setJumpHostID,
    connectionMode,
    setConnectionMode,
    dependentHosts,
    isUsedAsJump,
    jumpCandidates,
    showConnectionMode,
    selectedJumpHost,
    viaJump,
  } = model;
  const dependentPreview = dependentHosts
    .slice(0, 3)
    .map((h) => h.name)
    .join(isEn ? ", " : "、");

  return (
    <section className="host-section">
      <div className="host-section-head">
        <span className="host-section-title">{t("连接与目标", "Connection & Target")}</span>
      </div>

      {showConnectionMode ? (
        <div className="host-row-name-mode">
          <div className="field">
            <label htmlFor="host-name">
              {viaJump ? t("目标名称", "Target name") : t("主机名称", "Host name")}
            </label>
            <input
              id="host-name"
              name="name"
              value={targetName}
              onChange={(e) => setTargetName(e.target.value)}
              required
              maxLength={100}
              autoFocus
              placeholder={
                viaJump
                  ? t("例如：内网数据库 / 应用节点", "e.g. Internal DB / App node")
                  : t("例如：开发测试机", "e.g. Dev server")
              }
            />
          </div>
          <div className="field">
            <span className="field-label">{t("连接方式", "Connection mode")}</span>
            <div
              className="seg host-mode-seg"
              role="radiogroup"
              aria-label={t("连接方式", "Connection mode")}
            >
              <button
                type="button"
                role="radio"
                aria-checked={connectionMode === "direct"}
                className={connectionMode === "direct" ? "active" : ""}
                disabled={busy}
                onClick={() => {
                  if (connectionMode === "direct") return;
                  setConnectionMode("direct");
                  setJumpHostID("");
                  setDirty(true);
                  setConfirmDiscard(false);
                }}
              >
                {t("直连", "Direct")}
              </button>
              <button
                type="button"
                role="radio"
                aria-checked={connectionMode === "jump"}
                className={connectionMode === "jump" ? "active" : ""}
                disabled={
                  busy || isUsedAsJump || jumpCandidates.length === 0
                }
                title={
                  isUsedAsJump
                    ? t(
                        "当前主机正被其他主机用作跳板，仅支持直连",
                        "This host is used as a jump host by other hosts and must connect directly",
                      )
                    : t(
                        "通过已有直连主机作为跳板访问内网目标",
                        "Reach an internal target through an existing direct jump host",
                      )
                }
                onClick={() => {
                  if (connectionMode === "jump") return;
                  setConnectionMode("jump");
                  if (!jumpHostID && jumpCandidates.length > 0) {
                    setJumpHostID(jumpCandidates[0].id);
                  }
                  setDirty(true);
                  setConfirmDiscard(false);
                }}
              >
                {t("通过跳板机", "Via jump host")}
              </button>
            </div>
          </div>
        </div>
      ) : (
        <div className="field">
          <label htmlFor="host-name">{t("主机名称", "Host name")}</label>
          <input
            id="host-name"
            name="name"
            value={targetName}
            onChange={(e) => setTargetName(e.target.value)}
            required
            maxLength={100}
            autoFocus
            placeholder={t("例如：开发测试机", "e.g. Dev server")}
          />
        </div>
      )}

      {isUsedAsJump && (
        <p className="footnote">
          {dependentHosts.length > 3
            ? t(
                "当前主机正被 {count} 台主机用作跳板（{names} 等），仅支持直连。",
                "This host is used as a jump host by {count} hosts ({names}, etc.) and only supports direct connections.",
                { count: dependentHosts.length, names: dependentPreview },
              )
            : t(
                "当前主机正被 {count} 台主机用作跳板（{names}），仅支持直连。",
                "This host is used as a jump host by {count} hosts ({names}) and only supports direct connections.",
                { count: dependentHosts.length, names: dependentPreview },
              )}
        </p>
      )}

      {connectionMode === "jump" &&
        !isUsedAsJump &&
        jumpCandidates.length > 0 && (
          <div className="inset-group host-jump-card">
            <div className="inset-block">
              <div className="host-jump-picker">
                <label htmlFor="host-jump-select">{t("前置跳板机", "Jump host")}</label>
                <select
                  id="host-jump-select"
                  className="native-input"
                  name="jump_host_id"
                  value={jumpHostID}
                  required
                  onChange={(e) => setJumpHostID(e.target.value)}
                >
                  {jumpCandidates.map((candidate) => (
                    <option key={candidate.id} value={candidate.id}>
                      {candidate.name} ({candidate.user}@
                      {candidate.address}:{candidate.port} ·{" "}
                      {authMethodLabel(candidate.auth_method)})
                    </option>
                  ))}
                </select>
              </div>
              {selectedJumpHost && (
                <div className="path-strip" aria-label={t("连接路径", "Connection path")}>
                  <span className="path-node">{t("本机", "Local")}</span>
                  <span className="path-arrow" aria-hidden="true">
                    →
                  </span>
                  <span
                    className="path-node"
                    title={`${selectedJumpHost.user}@${selectedJumpHost.address}:${selectedJumpHost.port}`}
                  >
                    <strong>{selectedJumpHost.name}</strong>
                    <small>
                      {authMethodLabel(selectedJumpHost.auth_method)}
                    </small>
                  </span>
                  <span className="path-arrow" aria-hidden="true">
                    →
                  </span>
                  <span className="path-node target">
                    <strong>{targetName.trim() || t("新目标", "New target")}</strong>
                  </span>
                  <div className="path-note">
                    {selectedJumpHost.fingerprint
                      ? t(
                          "复用「{name}」的连接地址、认证方式与已信任指纹；下方填写目标内网地址与独立登录凭据。",
                          "Reuses \"{name}\"'s address, authentication method, and trusted fingerprint. Enter the target's internal address and credentials below.",
                          { name: selectedJumpHost.name },
                        )
                      : t(
                          "复用「{name}」的连接地址、认证方式与指纹校验；下方填写目标内网地址与独立登录凭据。",
                          "Reuses \"{name}\"'s address, authentication method, and fingerprint verification. Enter the target's internal address and credentials below.",
                          { name: selectedJumpHost.name },
                        )}
                  </div>
                </div>
              )}
            </div>
          </div>
        )}

      <div className="field-row-port">
        <div className="field">
          <label htmlFor="host-address">
            {viaJump ? t("目标内网地址", "Target internal address") : t("SSH 地址", "SSH address")}
          </label>
          <input
            id="host-address"
            name="address"
            value={address}
            onChange={(e) => {
              setAddress(e.target.value);
              if (addressPasteNote) setAddressPasteNote("");
            }}
            onPaste={(e) => {
              const pasted = e.clipboardData.getData("text");
              if (pasted && trySmartAddressPaste(pasted)) {
                e.preventDefault();
              }
            }}
            required
            placeholder={
              viaJump
                ? t("10.0.1.25 或内网域名", "10.0.1.25 or internal hostname")
                : t("192.168.1.10 · 支持直接粘贴 ssh 命令", "192.168.1.10 · or paste an ssh command")
            }
          />
        </div>
        <div className="field">
          <label htmlFor="host-port">{t("端口", "Port")}</label>
          <input
            id="host-port"
            className="no-spin host-port-input"
            name="port"
            type="number"
            min="1"
            max="65535"
            value={port}
            onChange={(e) => setPort(e.target.value)}
            required
          />
        </div>
      </div>
      {addressPasteNote && (
        <p className="msg-success host-compact-msg" role="status">
          {addressPasteNote}
        </p>
      )}
    </section>
  );
}
