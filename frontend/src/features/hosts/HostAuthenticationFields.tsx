import {
  desktopCall,
  credentialKindLabel,
  credentialStatusLabel,
  errorText,
  type AuthMethod,
} from "../../api";
import { translateBackendText, useI18n, message } from "../../shared/i18n";

import type { HostFormModel } from "./useHostForm";

type HostAuthenticationFieldsProps = {
  model: Pick<HostFormModel,
    | "user"
    | "setUser"
    | "password"
    | "setPassword"
    | "secretInputRef"
    | "busy"
    | "setDirty"
    | "setConfirmDiscard"
    | "secretBusy"
    | "secretNotice"
    | "authMethod"
    | "setAuthMethod"
    | "privateKeyPath"
    | "setPrivateKeyPath"
    | "privateKeySourceMode"
    | "setPrivateKeySourceMode"
    | "privateKeyContent"
    | "setPrivateKeyContent"
    | "setReplacePrivateKey"
    | "privateKeyInfo"
    | "setPrivateKeyInfo"
    | "privateKeyError"
    | "setPrivateKeyError"
    | "privateKeyBusy"
    | "privateKeyNotice"
    | "agentSocket"
    | "setAgentSocket"
    | "agentFingerprint"
    | "setAgentFingerprint"
    | "discoveredAgents"
    | "setDiscoveredAgents"
    | "agentDiscoveryError"
    | "setAgentDiscoveryError"
    | "agentKeys"
    | "setAgentKeys"
    | "agentLoading"
    | "agentError"
    | "setAgentError"
    | "rememberSecret"
    | "setRememberSecret"
    | "picking"
    | "forgetSavedPrivateKey"
    | "forgetSavedSecret"
    | "pickFile"
    | "viaJump"
    | "needsSecretField"
    | "loadAgentKeys"
    | "initial"
  >;
};

export function HostAuthenticationFields({ model }: HostAuthenticationFieldsProps) {
  const { t, locale } = useI18n();
  const {
    user,
    setUser,
    password,
    setPassword,
    secretInputRef,
    busy,
    setDirty,
    setConfirmDiscard,
    secretBusy,
    secretNotice,
    authMethod,
    setAuthMethod,
    privateKeyPath,
    setPrivateKeyPath,
    privateKeySourceMode,
    setPrivateKeySourceMode,
    privateKeyContent,
    setPrivateKeyContent,
    setReplacePrivateKey,
    privateKeyInfo,
    setPrivateKeyInfo,
    privateKeyError,
    setPrivateKeyError,
    privateKeyBusy,
    privateKeyNotice,
    agentSocket,
    setAgentSocket,
    agentFingerprint,
    setAgentFingerprint,
    discoveredAgents,
    setDiscoveredAgents,
    agentDiscoveryError,
    setAgentDiscoveryError,
    agentKeys,
    setAgentKeys,
    agentLoading,
    agentError,
    setAgentError,
    rememberSecret,
    setRememberSecret,
    picking,
    forgetSavedPrivateKey,
    forgetSavedSecret,
    pickFile,
    viaJump,
    needsSecretField,
    loadAgentKeys,
    initial,
  } = model;
  return (
    <section className="host-section">
      <div className="host-section-head">
        <span className="host-section-title">{t("身份认证", "Authentication")}</span>
      </div>

      <div className="field-row-2">
        <div className="field">
          <label htmlFor="host-user">
            {viaJump ? t("目标远端用户", "Target remote user") : t("远端用户", "Remote user")}
          </label>
          <input
            id="host-user"
            name="user"
            value={user}
            onChange={(e) => setUser(e.target.value)}
            required
            autoComplete="username"
            placeholder={t("例如：root / ubuntu", "e.g. root / ubuntu")}
          />
        </div>
        <div className="field">
          <label htmlFor="host-auth-method">
            {viaJump ? t("目标认证方式", "Target authentication") : t("认证方式", "Authentication")}
          </label>
          <select
            id="host-auth-method"
            name="auth_method"
            value={authMethod || "password"}
            onChange={(e) => {
              setAuthMethod(e.target.value as AuthMethod);
              setAgentError("");
            }}
          >
            <option value="password">{t("密码认证", "Password")}</option>
            <option value="private_key">{t("私钥认证", "Private key")}</option>
            <option value="agent">SSH Agent</option>
            <option value="keyboard_interactive">
              {t("交互式 MFA（keyboard-interactive）", "Interactive MFA (keyboard-interactive)")}
            </option>
          </select>
        </div>
      </div>

      {authMethod === "private_key" && (
        <div className="inset-group">
          <div className="inset-row">
            <div
              style={{
                display: "flex",
                alignItems: "center",
                gap: "8px",
                flexWrap: "wrap",
              }}
            >
              <span className="field-label">{t("私钥来源", "Private key source")}</span>
              {initial?.auth_method === "private_key" && (
                <span
                  className={`stab-pill ${
                    initial.private_key_stored
                      ? "accent"
                      : initial.private_key_path
                        ? "muted"
                        : "warn"
                  }`}
                >
                  {initial.private_key_stored
                    ? initial.private_key_name
                      ? t("已保存本地库 · {name}", "Saved locally · {name}", {
                          name: initial.private_key_name,
                        })
                      : t("已保存本地库", "Saved locally")
                    : initial.private_key_path
                      ? t("仅外部路径", "External path only")
                      : t("未保存私钥", "No key saved")}
                </span>
              )}
            </div>
            <div className="seg" role="radiogroup" aria-label={t("私钥来源", "Private key source")}>
              <button
                type="button"
                role="radio"
                aria-checked={privateKeySourceMode === "file"}
                className={privateKeySourceMode === "file" ? "active" : ""}
                disabled={busy || privateKeyBusy}
                onClick={() => {
                  setPrivateKeySourceMode("file");
                  setPrivateKeyError("");
                }}
              >
                {t("从文件导入", "Import file")}
              </button>
              <button
                type="button"
                role="radio"
                aria-checked={privateKeySourceMode === "paste"}
                className={
                  privateKeySourceMode === "paste" ? "active" : ""
                }
                disabled={busy || privateKeyBusy}
                onClick={() => {
                  setPrivateKeySourceMode("paste");
                  setPrivateKeyError("");
                }}
              >
                {t("粘贴私钥内容", "Paste key")}
              </button>
            </div>
          </div>
          <div className="inset-block">
            {privateKeySourceMode === "file" ? (
              <div className="field">
                <label htmlFor="host-private-key-path">
                  {t(
                    "本地私钥文件",
                    "Local private key file",
                  )}
                </label>
                <div className="input-with-btn">
                  <input
                    id="host-private-key-path"
                    name="private_key_path"
                    value={privateKeyPath}
                    onChange={(e) => {
                      setPrivateKeyPath(e.target.value);
                      setReplacePrivateKey(
                        Boolean(e.target.value.trim()),
                      );
                      setPrivateKeyInfo(null);
                      setPrivateKeyError("");
                    }}
                    required={
                      !initial?.private_key_stored &&
                      !privateKeyContent.trim()
                    }
                    placeholder={
                      initial?.private_key_stored
                        ? t(
                            "留空使用已保存私钥",
                            "Leave blank to use the saved key",
                          )
                        : t(
                            "/Users/you/.ssh/id_ed25519 或 ~/.ssh/id_rsa",
                            "/Users/you/.ssh/id_ed25519 or ~/.ssh/id_rsa",
                          )
                    }
                  />
                  <button
                    type="button"
                    className="btn"
                    disabled={busy || privateKeyBusy || picking !== ""}
                    onClick={() => void pickFile("private_key")}
                  >
                    {picking === "private_key"
                      ? t("选择中…", "Choosing…")
                      : t("选择文件…", "Choose file…")}
                  </button>
                </div>
              </div>
            ) : (
              <div className="field">
                <label htmlFor="host-private-key-content">
                  {t(
                    "私钥内容（OpenSSH / PEM）",
                    "Private key content (OpenSSH / PEM)",
                  )}
                </label>
                <textarea
                  id="host-private-key-content"
                  name="private_key"
                  rows={5}
                  value={privateKeyContent}
                  onChange={(e) => {
                    setPrivateKeyContent(e.target.value);
                    setPrivateKeyError("");
                  }}
                  spellCheck={false}
                  autoComplete="off"
                  required={
                    !initial?.private_key_stored && !privateKeyPath.trim()
                  }
                  style={{
                    fontFamily: "var(--font-mono)",
                    fontSize: "12px",
                    lineHeight: 1.45,
                  }}
                  placeholder={
                    initial?.private_key_stored
                      ? t(
                          "留空使用已保存私钥",
                          "Leave blank to use the saved key",
                        )
                      : "-----BEGIN OPENSSH PRIVATE KEY-----\n...\n-----END OPENSSH PRIVATE KEY-----"
                  }
                />
              </div>
            )}

            {privateKeyInfo && (
              <p
                className="msg-success"
                role="status"
                style={{ margin: 0 }}
              >
                {privateKeyInfo.encrypted
                  ? t(
                      "已识别私钥「{name}」{keyType}：需填写下方私钥口令。",
                      "Detected private key \"{name}\"{keyType}: enter the key passphrase below.",
                      {
                        name: privateKeyInfo.name || t("文件", "file"),
                        keyType: privateKeyInfo.key_type
                          ? t("（{type}）", " ({type})", { type: privateKeyInfo.key_type })
                          : "",
                      },
                    )
                  : t(
                      "已识别私钥「{name}」{keyType}：无需口令。",
                      "Detected private key \"{name}\"{keyType}: no passphrase needed.",
                      {
                        name: privateKeyInfo.name || t("文件", "file"),
                        keyType: privateKeyInfo.key_type
                          ? t("（{type}）", " ({type})", { type: privateKeyInfo.key_type })
                          : "",
                      },
                    )}
              </p>
            )}
            <p className="footnote">
              {initial?.private_key_stored
                ? t(
                    "私钥已加密保存在本机；选择文件或粘贴新内容将在保存时替换。",
                    "The key is stored encrypted on this device. Choosing a file or pasting a new key replaces it on save.",
                  )
                : t(
                    "保存时将私钥加密保存在本机，用于后续连接。",
                    "The key will be stored encrypted on this device for future connections.",
                  )}
            </p>
            {initial?.private_key_stored && (
              <div className="inline-actions">
                <button
                  type="button"
                  className="link-btn subtle"
                  disabled={busy || privateKeyBusy}
                  onClick={() => void forgetSavedPrivateKey()}
                >
                  {privateKeyBusy
                    ? t("清除中…", "Clearing…")
                    : t("清除已保存私钥", "Clear saved key")}
                </button>
              </div>
            )}
            {privateKeyNotice && (
              <p
                className="msg-success"
                role="status"
                style={{ margin: 0 }}
              >
                {privateKeyNotice}
              </p>
            )}
            {privateKeyError && (
              <p
                className="msg-error"
                role="alert"
                style={{ margin: 0 }}
              >
                {translateBackendText(privateKeyError, locale)}
              </p>
            )}
          </div>
        </div>
      )}

      {authMethod === "agent" && (
        <div className="inset-group">
          <div className="inset-block">
            <div className="field">
              <label htmlFor="host-agent-socket">{t("Agent Socket / 管道（可选）", "Agent socket / pipe (optional)")}</label>
              <div className="input-with-btn">
                <input
                  id="host-agent-socket"
                  name="agent_socket"
                  value={agentSocket}
                  onChange={(e) => {
                    setAgentSocket(e.target.value);
                    setAgentFingerprint("");
                    setAgentKeys([]);
                  }}
                  placeholder={t(
                    "留空默认使用 SSH_AUTH_SOCK 或系统 OpenSSH Agent",
                    "Leave blank to use SSH_AUTH_SOCK or the system OpenSSH Agent",
                  )}
                />
                <button
                  type="button"
                  className="btn"
                  disabled={busy || agentLoading}
                  onClick={() => void loadAgentKeys()}
                >
                  {agentLoading ? t("读取中…", "Loading…") : t("读取公钥", "Load keys")}
                </button>
              </div>
              <div className="inline-actions agent-discovery">
                <button
                  type="button"
                  className="btn sm"
                  onClick={() => {
                    setAgentDiscoveryError("");
                    void desktopCall("DiscoverAgents")
                      .then((rows) => {
                        setDiscoveredAgents(rows ?? []);
                        if (!rows?.length) {
                          setAgentDiscoveryError(
                            message(
                              "未发现可用的本机 Agent Socket，请手动配置或启动 Agent",
                              "No usable local Agent socket found. Configure one manually or start your SSH Agent.",
                            ),
                          );
                        }
                      })
                      .catch((e) =>
                        setAgentDiscoveryError(errorText(e)),
                      );
                  }}
                >
                  {t("发现本机 Agent", "Discover local agents")}
                </button>
                {discoveredAgents
                  .filter((a) => !a.error)
                  .map((a) => (
                    <button
                      type="button"
                      key={a.path}
                      className="btn sm"
                      title={a.path}
                      disabled={busy || agentLoading}
                      onClick={() => {
                        setAgentSocket(a.path);
                        setAgentFingerprint("");
                        setAgentKeys([]);
                      }}
                    >
                      {a.name}
                    </button>
                  ))}
              </div>
              {discoveredAgents
                .filter((a) => a.error)
                .map((a) => (
                  <p className="msg-error" role="status" key={a.path}>
                    {t("{name}：{error}", "{name}: {error}", {
                      name: a.name,
                      error: translateBackendText(a.error ?? "", locale),
                    })}
                  </p>
                ))}
              {agentDiscoveryError && (
                <p className="msg-error">{translateBackendText(agentDiscoveryError, locale)}</p>
              )}
            </div>
            <div className="field">
              <label htmlFor="host-agent-fingerprint">
                {t("指定 Agent 公钥指纹（必填）", "Agent public key fingerprint (required)")}
              </label>
              <input
                id="host-agent-fingerprint"
                name="agent_fingerprint"
                required
                value={agentFingerprint}
                onChange={(e) => setAgentFingerprint(e.target.value)}
                placeholder={t(
                  "请读取并选择用于认证该主机的 Agent 公钥指纹",
                  "Load and select the Agent public key fingerprint for this host",
                )}
              />
            </div>
            {agentError && (
              <p
                className="msg-error"
                role="status"
                style={{ margin: 0 }}
              >
                {translateBackendText(agentError, locale)}
              </p>
            )}
            {agentKeys.length > 0 && (
              <div
                className="agent-key-list"
                role="listbox"
                aria-label={t("Agent 公钥列表", "Agent public keys")}
              >
                {agentKeys.map((k) => (
                  <button
                    type="button"
                    key={k.fingerprint}
                    className={`agent-key-option ${agentFingerprint === k.fingerprint ? "selected" : ""}`}
                    onClick={() => {
                      if (agentFingerprint !== k.fingerprint) {
                        setAgentFingerprint(k.fingerprint);
                        setDirty(true);
                        setConfirmDiscard(false);
                      }
                    }}
                  >
                    <strong>{k.comment || t("未命名公钥", "Unnamed key")}</strong>
                    <code>{k.fingerprint}</code>
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>
      )}

      {authMethod === "keyboard_interactive" && (
        <div className="host-info-box">
          {t(
            "使用交互式 MFA 时，发起连接后会在应用内弹出一次性验证挑战窗口，验证码仅用于当次握手。",
            "With Interactive MFA, a one-time verification prompt will appear in the app when connecting. Codes are used only for that handshake.",
          )}
        </div>
      )}

      {needsSecretField && (
        <div className="field">
          <div className="host-secret-head">
            <div className="host-secret-title">
              <label htmlFor="host-auth-secret">
                {authMethod === "private_key"
                  ? viaJump
                    ? t("目标私钥解密口令（未加密私钥可留空）", "Target key passphrase (leave blank if unencrypted)")
                    : t("私钥解密口令（未加密私钥可留空）", "Key passphrase (leave blank if unencrypted)")
                  : viaJump
                    ? t("目标登录密码", "Target login password")
                    : t("登录密码", "Login password")}
              </label>
              {initial && (
                <span
                  className={`stab-pill ${
                    initial.credential_status === "needs_update"
                      ? "warn"
                      : initial.credential_status === "saved"
                        ? "accent"
                        : "muted"
                  }`}
                >
                  {credentialKindLabel(initial.credential_kind)} ·{" "}
                  {credentialStatusLabel(initial.credential_status)}
                </span>
              )}
            </div>
            <label className="host-inline-check">
              <input
                type="checkbox"
                name="remember_secret"
                checked={rememberSecret}
                onChange={(e) => setRememberSecret(e.target.checked)}
              />
              <span>
                {authMethod === "private_key"
                  ? t("记住私钥口令", "Remember passphrase")
                  : t("记住密码", "Remember password")}
              </span>
            </label>
          </div>
          <input
            id="host-auth-secret"
            ref={secretInputRef}
            name="password"
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="current-password"
            placeholder={
              initial?.credential_status === "needs_update"
                ? t("上次认证被拒绝，请输入新凭据更新", "Last authentication was rejected—enter updated credentials")
                : initial?.credential_status === "saved"
                  ? t("已记住，下次连接自动使用（留空保持不变）", "Saved and reused on next connection (leave blank to keep)")
                  : initial
                    ? t("留空保留当前凭据（修改连接目标或认证方式时会清除）", "Leave blank to keep current credentials (cleared if target or auth method changes)")
                    : t("输入后可记住，下次连接自动使用", "Enter to remember and reuse automatically on next connection")
            }
          />
          <div className="host-secret-foot">
            <p className="footnote">
              {rememberSecret
                ? t(
                    "加密保存在 WingSH 本地库中，重启后连接与跳板认证自动使用。",
                    "Stored encrypted in WingSH local storage and reused automatically for connections and jump host authentication after restart.",
                  )
                : t(
                    "新输入的密码或口令仅保留至应用退出。",
                    "Newly entered passwords or passphrases are kept only until the app exits.",
                  )}
            </p>
            {initial && (
              <div className="inline-actions">
                <button
                  type="button"
                  className="link-btn subtle"
                  disabled={busy || secretBusy}
                  onClick={() => void forgetSavedSecret()}
                >
                  {secretBusy
                    ? t("忘记中…", "Forgetting…")
                    : authMethod === "private_key"
                      ? t("忘记私钥口令", "Forget passphrase")
                      : t("忘记密码", "Forget password")}
                </button>
              </div>
            )}
          </div>
          {secretNotice && (
            <p
              className="msg-success"
              role="status"
              style={{ margin: 0 }}
            >
              {secretNotice}
            </p>
          )}
        </div>
      )}
    </section>
  );
}
