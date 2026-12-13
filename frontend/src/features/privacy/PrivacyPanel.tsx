import { useEffect, useMemo, useRef, useState } from "react";
import { desktopCall, errorText, type Host } from "../../api";
import { useDirtyGuard } from "../../app/state/stores/dirtyGuardStore";
import { translateBackendText, useI18n } from "../../shared/i18n";
import { PrivacyAllowTermsCard } from "./settings/PrivacyAllowTermsCard";
import { PrivacyCustomTerms } from "./settings/PrivacyCustomTerms";
import { PrivacyPreviewCard } from "./settings/PrivacyPreviewCard";
import {
  ALIAS_TTL_OPTIONS,
  adaptPrivacyConfig,
  adaptModelStatus,
  defaultPrivacyConfig as defaults,
  formatMiB as size,
  modelStates,
  normalizedPayload,
  sameDraft,
  type ModelStatus,
  type PrivacyConfig,
} from "./settings/types";

export type { PrivacyConfig };

export function PrivacyPanel({
  visible,
  hosts,
  saved,
  guardScope = "privacy",
  confirmDiscard,
  onConfirmDiscard,
  onCancelDiscard,
}: {
  visible: boolean;
  hosts: Host[];
  saved: () => Promise<unknown>;
  guardScope?: string;
  confirmDiscard: boolean;
  onConfirmDiscard: () => void;
  onCancelDiscard: () => void;
}) {
  const { t, locale } = useI18n();
  const [config, setConfig] = useState<PrivacyConfig>(defaults);
  const [baseline, setBaseline] = useState<PrivacyConfig>(defaults);
  const [termPending, setTermPending] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState<"" | "saved" | "auto_enable_pending">("");
  const [confirmUnreadySave, setConfirmUnreadySave] = useState(false);
  const [confirmSwitchRules, setConfirmSwitchRules] = useState(false);
  const [confirmReinstall, setConfirmReinstall] = useState(false);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [sample, setSample] = useState("");
  const [preview, setPreview] = useState("");
  const [previewError, setPreviewError] = useState("");
  const [previewBusy, setPreviewBusy] = useState(false);
  const generation = useRef(0);
  const [model, setModel] = useState<ModelStatus>();
  const [modelError, setModelError] = useState("");
  const [installBusy, setInstallBusy] = useState(false);
  const [autoEnableAfterInstall, setAutoEnableAfterInstall] = useState(false);
  const [modelRefresh, setModelRefresh] = useState(0);
  const autoEnableRef = useRef(false);
  autoEnableRef.current = autoEnableAfterInstall;
  const draftRef = useRef<PrivacyConfig>(defaults);

  const draft = useMemo(() => normalizedPayload(config), [config]);
  draftRef.current = draft;

  const commitSaveRef = useRef<(override?: PrivacyConfig) => void>(() => {});

  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const refreshStatus = async () => {
      try {
        const status = await desktopCall("PrivacyModelStatus");
        if (!active) return;
        setModel(adaptModelStatus(status));
        setModelError("");
        if (["downloading", "verifying"].includes(status.state)) {
          timer = setTimeout(() => void refreshStatus(), 800);
        } else if (
          autoEnableRef.current &&
          (status.state === "ready" || status.state === "installed")
        ) {
          setAutoEnableAfterInstall(false);
          commitSaveRef.current({ ...draftRef.current, mode: "rules+model" });
        } else if (status.state === "error" || status.state === "unsupported") {
          setAutoEnableAfterInstall(false);
        }
      } catch (e) {
        if (active) setModelError(errorText(e));
      }
    };
    void refreshStatus();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [modelRefresh]);

  const isDirty = loaded && !sameDraft(draft, baseline);
  useDirtyGuard("privacy-rules", guardScope, { dirty: isDirty || termPending, busy });

  const load = async () => {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const response = await desktopCall("AppPrivacy");
      const found = adaptPrivacyConfig({ ...defaults, ...response });
      setConfig(found);
      setBaseline(normalizedPayload(found));
      setLoaded(true);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  useEffect(() => {
    const current = ++generation.current;
    if (!previewOpen || !sample || !loaded) {
      setPreview("");
      setPreviewError("");
      setPreviewBusy(false);
      return;
    }
    setPreview("");
    setPreviewError("");
    setPreviewBusy(true);
    const timer = setTimeout(() => {
      void desktopCall("PreviewPrivacy", draft, sample)
        .then((result) => {
          if (current === generation.current) setPreview(result);
        })
        .catch((e) => {
          if (current === generation.current) setPreviewError(errorText(e));
        })
        .finally(() => {
          if (current === generation.current) setPreviewBusy(false);
        });
    }, 180);
    return () => {
      clearTimeout(timer);
      generation.current++;
    };
  }, [previewOpen, sample, draft, loaded, model?.state]);

  const update = (next: Partial<PrivacyConfig>) => {
    setConfig((v) => ({ ...v, ...next }));
    setNotice("");
    setConfirmUnreadySave(false);
    onCancelDiscard();
  };

  const modelReadyOrInstalled =
    model?.state === "ready" || model?.state === "installed";
  const modelBlocking =
    config.mode === "rules+model" &&
    Boolean(model) &&
    !modelReadyOrInstalled;

  const commitSave = (override?: PrivacyConfig) => {
    const payload = override ?? draft;
    setBusy(true);
    setError("");
    setNotice("");
    setConfirmUnreadySave(false);
    setConfirmSwitchRules(false);
    onCancelDiscard();
    void desktopCall("SaveAppPrivacy", payload)
      .then(async (response) => {
        const result = adaptPrivacyConfig(response);
        setConfig(result);
        setBaseline(normalizedPayload(result));
        setNotice("saved");
        await saved();
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };

  commitSaveRef.current = commitSave;

  const startInstall = (autoEnable = false) => {
    setConfirmReinstall(false);
    setConfirmUnreadySave(false);
    setInstallBusy(true);
    setModelError("");
    if (autoEnable) setAutoEnableAfterInstall(true);
    void desktopCall("InstallPrivacyModel")
      .then((status) => {
        setModel(adaptModelStatus(status));
        if (
          autoEnable &&
          (status.state === "ready" || status.state === "installed")
        ) {
          setAutoEnableAfterInstall(false);
          commitSave({ ...draft, mode: "rules+model" });
          return;
        }
        setModelRefresh((v) => v + 1);
      })
      .catch((e) => {
        setAutoEnableAfterInstall(false);
        setModelError(errorText(e));
      })
      .finally(() => setInstallBusy(false));
  };

  const handleSaveClick = () => {
    if (!isDirty || busy) return;
    if (modelBlocking) {
      if (isDownloading) {
        setAutoEnableAfterInstall(true);
        setNotice("auto_enable_pending");
        return;
      }
      if (model && model.state !== "unsupported") {
        startInstall(true);
        return;
      }
      if (!confirmUnreadySave) {
        setConfirmUnreadySave(true);
        return;
      }
    }
    commitSave();
  };

  const isOff = config.mode === "off";
  const isDownloading =
    model?.state === "downloading" || model?.state === "verifying";
  const dotState =
    model?.state === "ready" || model?.state === "installed"
      ? "ready"
      : model?.state === "error"
        ? "failed"
        : isDownloading
          ? "connecting"
          : "";

  const noticeText =
    notice === "saved"
      ? t("已保存", "Saved")
      : notice === "auto_enable_pending"
        ? t(
            "模型下载完成后将自动保存并启用「规则 + 本地模型」",
            "Rules + Local model will be saved and enabled once download finishes.",
          )
        : "";

  return (
    <div className="sys-pane-shell">
      <div className="sys-pane">
        <div className="sys-pane-head">
        <h3>{t("AI 隐私脱敏", "AI Privacy Redaction")}</h3>
        <p className="footnote">
          {t(
            "AI 输出使用隐私代号，引用代号时由本机还原后执行；桌面与审批显示真实内容。",
            "AI sees temporary aliases instead of sensitive values. WingSH restores real values locally on execution, while desktop views and approvals show the originals.",
          )}
        </p>
      </div>

      {error && (
        <p className="msg-error" role="alert" style={{ marginTop: 0 }}>
          {translateBackendText(error, locale)}
        </p>
      )}

      {!loaded ? (
        <div className="inset-group">
          <div className="inset-block">
            <p className="muted" style={{ margin: 0 }}>
              {busy || !error
                ? t("正在读取全局隐私设置…", "Loading global privacy settings…")
                : t(
                    "读取全局隐私设置失败，请重试。",
                    "Failed to load global privacy settings. Please retry.",
                  )}
            </p>
            <div className="inline-actions">
              <button
                type="button"
                className="btn"
                disabled={busy}
                onClick={() => void load()}
              >
                {busy
                  ? t("读取设置中…", "Loading settings…")
                  : t("重试读取隐私设置", "Retry loading privacy settings")}
              </button>
            </div>
          </div>
        </div>
      ) : (
        <fieldset className="privacy-fieldset" disabled={busy}>
          {/* Mode + Local Model */}
          <div className="inset-group">
            <div className="inset-row">
              <span className="field-label">{t("脱敏模式", "Redaction mode")}</span>
              <div
                className="seg"
                role="radiogroup"
                aria-label={t("脱敏模式", "Redaction mode")}
              >
                {(
                  [
                    ["off", t("关闭", "Off")],
                    ["rules", t("内置规则", "Built-in rules")],
                    ["rules+model", t("规则 + 本地模型", "Rules + Local model")],
                  ] as const
                ).map(([val, label]) => (
                  <button
                    key={val}
                    type="button"
                    role="radio"
                    aria-checked={config.mode === val}
                    className={config.mode === val ? "active" : ""}
                    onClick={() => update({ mode: val })}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            <div className="inset-block">
              <div
                style={{
                  display: "flex",
                  alignItems: "flex-start",
                  justifyContent: "space-between",
                  gap: "10px",
                  flexWrap: "wrap",
                  minWidth: 0,
                }}
              >
                <div
                  style={{
                    display: "flex",
                    alignItems: "flex-start",
                    gap: "8px",
                    flex: "1 1 200px",
                    minWidth: 0,
                    maxWidth: "100%",
                  }}
                >
                  <span
                    className={`sdot ${dotState}`}
                    style={{ marginTop: "6px" }}
                    aria-hidden="true"
                  />
                  <div
                    style={{
                      display: "flex",
                      flexDirection: "column",
                      gap: "2px",
                      minWidth: 0,
                      maxWidth: "100%",
                      overflow: "hidden",
                    }}
                  >
                    <strong style={{ fontSize: "12.5px" }}>
                      AstrLink Guard 0.1.3
                    </strong>
                    <span
                      role="status"
                      className="inset-sub"
                      style={{
                        display: "block",
                        marginTop: 0,
                        maxWidth: "100%",
                        overflowWrap: "anywhere",
                        wordBreak: "break-word",
                      }}
                    >
                      {!model
                        ? t("正在读取模型状态…", "Checking model status…")
                        : model.state === "downloading"
                          ? `${modelStates[model.state]} · ${size(model.downloaded_bytes)} / ${size(model.download_bytes)}${model.detail ? ` · ${translateBackendText(model.detail, locale)}` : ""}`
                          : model.state === "verifying" && model.detail
                            ? `${modelStates[model.state]} · ${translateBackendText(model.detail, locale)}`
                            : `${modelStates[model.state]} · ${t("下载 {dl} / 模型文件 {inst}", "Download {dl} / Model {inst}", { dl: size(model.download_bytes), inst: size(model.installed_bytes) })}${model.cache_bytes ? t(" / 编译缓存 {cache}", " / Cache {cache}", { cache: size(model.cache_bytes) }) : ""}`}
                    </span>
                    {model?.backend && (
                      <span
                        className="inset-sub"
                        style={{
                          display: "block",
                          marginTop: 0,
                          overflowWrap: "anywhere",
                        }}
                      >
                        {t("运行方式：", "Runtime: ")}
                        {model.backend.startsWith("CoreML")
                          ? t("硬件加速（CoreML）", "Hardware acceleration (CoreML)")
                          : model.backend === "Go CPU"
                            ? t("CPU 模式", "CPU mode")
                            : model.backend}
                      </span>
                    )}
                    {model?.backend_detail && (
                      <span
                        role="status"
                        className="inset-sub"
                        style={{
                          display: "block",
                          marginTop: 0,
                          color: "var(--warn)",
                          overflowWrap: "anywhere",
                        }}
                      >
                        {t(
                          "硬件加速不可用，已切换为 CPU 模式（{detail}）。可点击「重新下载」修复。",
                          "Hardware acceleration unavailable; switched to CPU mode ({detail}). Click Redownload to repair.",
                          { detail: translateBackendText(model.backend_detail, locale) },
                        )}
                      </span>
                    )}
                  </div>
                </div>

                <div className="inline-actions" style={{ flex: "none" }}>
                  {model && modelReadyOrInstalled ? (
                    <>
                      <button
                        type="button"
                        className="btn sm"
                        disabled={installBusy}
                        onClick={() => setModelRefresh((v) => v + 1)}
                      >
                        {t("刷新", "Refresh")}
                      </button>
                      <button
                        type="button"
                        className="btn sm"
                        disabled={installBusy}
                        onClick={() => setConfirmReinstall((v) => !v)}
                      >
                        {t("重新下载", "Redownload")}
                      </button>
                    </>
                  ) : (
                    <>
                      <button
                        type="button"
                        className={`btn sm ${config.mode === "rules+model" ? "primary" : ""}`}
                        disabled={
                          installBusy ||
                          !model ||
                          model.state === "unsupported" ||
                          isDownloading
                        }
                        onClick={() =>
                          startInstall(
                            config.mode === "rules+model" && model?.state !== "error",
                          )
                        }
                      >
                        {installBusy
                          ? t("启动下载中…", "Starting download…")
                          : model?.state === "error"
                            ? t("重新下载并修复", "Redownload & repair")
                            : config.mode === "rules+model"
                              ? t("下载模型并启用", "Download model & enable")
                              : t(
                                  "下载并校验本地模型",
                                  "Download & verify local model",
                                )}
                      </button>
                      <button
                        type="button"
                        className="btn sm"
                        disabled={installBusy}
                        onClick={() => setModelRefresh((v) => v + 1)}
                      >
                        {t("刷新", "Refresh")}
                      </button>
                    </>
                  )}
                </div>
              </div>

              {isDownloading && model && (
                <progress
                  className="privacy-progress"
                  aria-label={t(
                    "隐私模型下载进度",
                    "Privacy model download progress",
                  )}
                  max={model.download_bytes}
                  value={model.downloaded_bytes}
                />
              )}

              {modelBlocking && !isDownloading && (
                <div className="msg-warn" role="alert" style={{ marginTop: "6px" }}>
                  <div>
                    {t(
                      "已选择「规则 + 本地模型」，当前本地模型处于「{state}」状态。请先下载模型，下载完成后会自动生效；在模型就绪前，若强制启用会暂停受保护主机的 AI 读取以防敏感信息泄露。",
                      "Selected Rules + Local model, but the local model is currently \"{state}\". Download the model first to enable it automatically; forcing it on before the model is ready will pause AI reads on protected hosts to prevent leaks.",
                      {
                        state: model
                          ? modelStates[model.state]
                          : t("未就绪", "Not ready"),
                      },
                    )}
                  </div>
                  {baseline.mode === "rules+model" && (!confirmSwitchRules ? (
                    <div className="inline-actions" style={{ marginTop: "6px" }}>
                      <button
                        type="button"
                        className="btn sm"
                        disabled={busy || installBusy}
                        onClick={() => setConfirmSwitchRules(true)}
                      >
                        {t(
                          "先切回内置规则模式…",
                          "Switch to built-in rules first…",
                        )}
                      </button>
                    </div>
                  ) : (
                    <div style={{ marginTop: "8px", paddingTop: "8px", borderTop: "1px solid var(--warn-bd)" }}>
                      <div style={{ marginBottom: "6px" }}>
                        <strong>{t("影响范围确认", "Confirm scope change")}</strong>
                        {t(
                          "：切回「内置规则」后将暂不使用本地模型补充识别姓名与地址，保留凭据、网络与常规隐私规则。确认切换并立即保存？",
                          ": Switching to Built-in rules disables local model detection for names and addresses while keeping secrets, network, and standard privacy rules active. Switch and save now?",
                        )}
                      </div>
                      <div className="inline-actions">
                        <button
                          type="button"
                          className="btn sm primary"
                          disabled={busy || termPending}
                          onClick={() => commitSave({ ...draft, mode: "rules" })}
                        >
                          {t(
                            "确认切换为内置规则并保存",
                            "Switch to built-in rules & save",
                          )}
                        </button>
                        <button
                          type="button"
                          className="btn sm"
                          disabled={busy}
                          onClick={() => setConfirmSwitchRules(false)}
                        >
                          {t("取消", "Cancel")}
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}

              {autoEnableAfterInstall && isDownloading && (
                <div className="msg-notice" role="status" style={{ marginTop: "6px" }}>
                  {t(
                    "正在下载并校验本地隐私模型，完成后将自动保存并启用「规则 + 本地模型」。",
                    "Downloading and verifying the local privacy model. Rules + Local model will be saved and enabled automatically once ready.",
                  )}
                </div>
              )}

              {confirmReinstall && model && (
                <div className="msg-warn" role="alert" style={{ marginTop: 0 }}>
                  <div
                    style={{
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "space-between",
                      gap: "8px",
                      flexWrap: "wrap",
                    }}
                  >
                    <span>
                      {t(
                        "确认重新下载 {size} 并覆盖本地模型？",
                        "Redownload {size} and overwrite the local model?",
                        { size: size(model.download_bytes) },
                      )}
                    </span>
                    <div className="inline-actions">
                      <button
                        type="button"
                        className="btn sm primary"
                        disabled={installBusy}
                        onClick={() => startInstall(false)}
                      >
                        {t("确认重新下载", "Confirm redownload")}
                      </button>
                      <button
                        type="button"
                        className="btn sm"
                        onClick={() => setConfirmReinstall(false)}
                      >
                        {t("取消", "Cancel")}
                      </button>
                    </div>
                  </div>
                </div>
              )}

              {model?.error && (
                <p className="msg-error" role="alert" style={{ marginTop: 0 }}>
                  {translateBackendText(model.error, locale)}
                </p>
              )}
              {modelError && (
                <p className="msg-error" role="alert" style={{ marginTop: 0 }}>
                  {translateBackendText(modelError, locale)}
                </p>
              )}
            </div>
          </div>

          {/* Scope & Filter Rules */}
          <div
            className={isOff ? "privacy-policy-dimmed" : ""}
            style={{ display: "flex", flexDirection: "column", gap: "14px", minWidth: 0 }}
          >
            {isOff && (
              <p className="footnote">
                {t(
                  "当前已关闭脱敏，下方规则与范围将在开启模式后生效。",
                  "Redaction is currently off. The rules and scope below will take effect once enabled.",
                )}
              </p>
            )}

            <div className="inset-group">
              <div className="inset-row">
                <span className="field-label">{t("生效范围", "Scope")}</span>
                <div
                  className="seg"
                  role="radiogroup"
                  aria-label={t("生效范围", "Scope")}
                >
                  {(
                    [
                      ["all", t("全部主机", "All hosts")],
                      ["production", t("仅生产主机", "Production only")],
                      ["selected", t("指定主机", "Selected hosts")],
                    ] as const
                  ).map(([val, label]) => (
                    <button
                      key={val}
                      type="button"
                      role="radio"
                      aria-checked={config.scope === val}
                      className={config.scope === val ? "active" : ""}
                      onClick={() => update({ scope: val })}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>

              <div className="inset-block">
                {config.scope === "all" && (
                  <p className="footnote">
                    {t(
                      "对全部项目的所有主机生效，后续新增主机自动纳入保护。",
                      "Applies to all hosts across every project. Newly added hosts are protected automatically.",
                    )}
                  </p>
                )}
                {config.scope === "production" && (
                  <p className="footnote">
                    {t(
                      "自动跟随主机的「生产」标记实时生效。",
                      "Automatically follows each host's Production tag in real time.",
                    )}
                  </p>
                )}
                {config.scope === "selected" && (
                  <>
                    <div className="insp-label">
                      <span>
                        {t(
                          "全部项目主机（已选 {selected}/{total}）",
                          "All project hosts ({selected}/{total} selected)",
                          {
                            selected: config.host_ids.length,
                            total: hosts.length,
                          },
                        )}
                      </span>
                      {hosts.length > 0 && (
                        <div className="inline-actions">
                          <button
                            type="button"
                            className="link-btn"
                            onClick={() =>
                              update({ host_ids: hosts.map((h) => h.id) })
                            }
                          >
                            {t("全选", "Select all")}
                          </button>
                          <button
                            type="button"
                            className="link-btn subtle"
                            onClick={() => update({ host_ids: [] })}
                          >
                            {t("清空", "Clear")}
                          </button>
                        </div>
                      )}
                    </div>
                    {hosts.length === 0 ? (
                      <p className="footnote">
                        {t("尚未添加主机。", "No hosts added yet.")}
                      </p>
                    ) : (
                      <div className="privacy-hosts-scroll">
                        {hosts.map((host) => (
                          <label
                            className="checkbox-row"
                            key={host.id}
                            style={{ marginBottom: 0 }}
                          >
                            <input
                              type="checkbox"
                              checked={config.host_ids.includes(host.id)}
                              onChange={(e) =>
                                update({
                                  host_ids: e.target.checked
                                    ? [...config.host_ids, host.id]
                                    : config.host_ids.filter(
                                        (id) => id !== host.id,
                                      ),
                                })
                              }
                            />
                            <span>
                              {host.name}
                              {host.production ? t(" · 生产", " · Prod") : ""}
                            </span>
                          </label>
                        ))}
                      </div>
                    )}
                    {config.host_ids.length === 0 && hosts.length > 0 && (
                      <p className="footnote">
                        {t(
                          "尚未选择主机，保存后暂不保护任何主机。",
                          "No hosts selected. Saving will leave all hosts unprotected.",
                        )}
                      </p>
                    )}
                  </>
                )}
              </div>
            </div>

            <PrivacyAllowTermsCard
              terms={config.allow_terms}
              hosts={hosts}
              onChange={(allow_terms) => update({ allow_terms })}
            />
            <div className="inset-group">
              <div className="inset-block">
                <span className="insp-label">
                  {t("过滤内容与词表", "Protected categories & custom terms")}
                </span>
                <label className="checkbox-row" style={{ marginBottom: 0 }}>
                  <input
                    type="checkbox"
                    checked={config.redact_secrets}
                    onChange={(e) =>
                      update({ redact_secrets: e.target.checked })
                    }
                  />
                  <span>
                    <strong style={{ display: "block", color: "var(--ink)" }}>
                      {t("密钥与凭据", "Secrets & credentials")}
                    </strong>
                    <span className="inset-sub">
                      {t(
                        "密码、Token、JWT、PEM 私钥块、数据库连接串与 Cookie",
                        "Passwords, tokens, JWTs, PEM private keys, database DSNs, and cookies",
                      )}
                    </span>
                  </span>
                </label>
                <label className="checkbox-row" style={{ marginBottom: 0 }}>
                  <input
                    type="checkbox"
                    checked={config.redact_network}
                    onChange={(e) =>
                      update({ redact_network: e.target.checked })
                    }
                  />
                  <span>
                    <strong style={{ display: "block", color: "var(--ink)" }}>
                      {t("网络地址假名化", "Network address pseudonymization")}
                    </strong>
                    <span className="inset-sub">
                      {t(
                        "假名化 IP、内网域名、云数据库/缓存端点及当前主机与跳板地址，保留端口。公开域名默认保留；其他企业公网域名请加入自定义敏感词。",
                        "Pseudonymizes IPs, private domains, cloud DB/cache endpoints, and host/bastion addresses while keeping ports. Public domains stay visible by default; add internal public domains under custom terms.",
                      )}
                    </span>
                  </span>
                </label>
                <label className="checkbox-row" style={{ marginBottom: 0 }}>
                  <input
                    type="checkbox"
                    checked={config.redact_pii}
                    onChange={(e) => update({ redact_pii: e.target.checked })}
                  />
                  <span>
                    <strong style={{ display: "block", color: "var(--ink)" }}>
                      {t("个人隐私 PII", "Personal PII")}
                    </strong>
                    <span className="inset-sub">
                      {t(
                        "邮箱、手机、证件、银行卡；本地模型可补检姓名与个人地址",
                        "Emails, phone numbers, IDs, and bank cards; local model also detects names and personal addresses",
                      )}
                    </span>
                  </span>
                </label>
                {config.mode === "rules+model" && (
                  <>
                    <label className="inset-row">
                      <span className="field-label">
                        {t("模型置信度阈值（%）", "Model confidence threshold (%)")}
                      </span>
                      <input
                        className="native-input"
                        type="number"
                        min={50}
                        max={100}
                        step={1}
                        aria-label={t(
                          "模型置信度阈值（%）",
                          "Model confidence threshold (%)",
                        )}
                        value={Math.round(config.model_score * 100)}
                        onChange={(e) => update({ model_score: Number(e.target.value) / 100 })}
                      />
                    </label>
                    <p className="footnote">
                      {t(
                        "默认 80%。提高阈值会减少模型命中，可能减少误报，但也可能漏掉更多敏感内容。内置规则与自定义敏感词独立生效。",
                        "Default 80%. A higher threshold yields fewer model matches, potentially reducing false positives but missing more sensitive data. Built-in rules and custom terms apply independently.",
                      )}
                    </p>
                  </>
                )}
                <label className="checkbox-row" style={{ marginBottom: 0 }}>
                  <input
                    type="checkbox"
                    checked={config.hide_host_meta}
                    onChange={(e) =>
                      update({ hide_host_meta: e.target.checked })
                    }
                  />
                  <span>
                    <strong style={{ display: "block", color: "var(--ink)" }}>
                      {t("隐藏主机元信息", "Hide host metadata")}
                    </strong>
                    <span className="inset-sub">
                      {t(
                        "对 AI 隐藏主机列表与任务中的真实地址、端口、用户名及指纹；未勾选时，地址仍按“网络地址”选项保护",
                        "Hides real host addresses, ports, usernames, and fingerprints from AI in host lists and tasks. When unchecked, addresses still follow the Network option.",
                      )}
                    </span>
                  </span>
                </label>
                <p className="footnote">
                  {t(
                    "手机号需带电话语境或 +86 前缀，减少对订单号等纯数字的误判。",
                    "Phone detection requires phone context or a +86 prefix to avoid false positives on plain numeric IDs.",
                  )}
                </p>

                <PrivacyCustomTerms
                  visible={visible}
                  terms={config.custom_terms}
                  onChange={(custom_terms) => update({ custom_terms })}
                  onPendingChange={(pending) => {
                    setTermPending(pending);
                    onCancelDiscard();
                  }}
                />
              </div>
            </div>

            <div className="inset-group">
              <div className="inset-row">
                <label className="field-label" htmlFor="privacy-alias-ttl">
                  {t("代号闲置过期时长", "Alias idle TTL")}
                </label>
                <select
                  id="privacy-alias-ttl"
                  className="native-input"
                  aria-label={t("代号闲置过期时长", "Alias idle TTL")}
                  value={config.alias_ttl_hours || 12}
                  onChange={(e) =>
                    update({ alias_ttl_hours: Number(e.target.value) || 12 })
                  }
                >
                  {ALIAS_TTL_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                  {!ALIAS_TTL_OPTIONS.some(
                    (opt) => opt.value === (config.alias_ttl_hours || 12),
                  ) && (
                    <option value={config.alias_ttl_hours}>
                      {t(
                        "{n} 小时",
                        config.alias_ttl_hours === 1 ? "{n} hour" : "{n} hours",
                        { n: config.alias_ttl_hours },
                      )}
                    </option>
                  )}
                </select>
              </div>
              <div className="inset-block">
                <p className="footnote">
                  {t(
                    "内存代号表由系统自动管理：超过设定时长未再使用，或达到 10,000 条 / 4 MiB 容量上限时自动淘汰最久未使用的代号；应用重启后自动清空。",
                    "In-memory aliases are managed automatically: least-recently-used entries are evicted after the idle TTL or at the 10,000 entries / 4 MiB limit, and cleared on restart.",
                  )}
                </p>
              </div>
            </div>
          </div>
        </fieldset>
      )}

      {loaded && (
        <PrivacyPreviewCard
          open={previewOpen}
          onToggle={setPreviewOpen}
          sample={sample}
          onSampleChange={setSample}
          preview={preview}
          previewBusy={previewBusy}
          previewError={previewError}
        />
      )}

      {confirmUnreadySave && (
        <div className="msg-warn" role="alert" style={{ marginTop: 0 }}>
          <p style={{ margin: "0 0 8px" }}>
            {t(
              "本地模型尚未就绪，现在保存「规则 + 本地模型」会立刻阻断受保护主机的 AI 输出与终端读取。建议先下载模型。",
              "The local model is not ready. Saving Rules + Local model now will immediately block AI output and terminal reads on protected hosts. Download the model first.",
            )}
          </p>
          <div className="inline-actions">
            <button
              type="button"
              className="btn sm primary"
              disabled={busy || termPending}
              onClick={() => commitSave()}
            >
              {t("仍要保存", "Save anyway")}
            </button>
            <button
              type="button"
              className="btn sm"
              disabled={busy}
              onClick={() => setConfirmUnreadySave(false)}
            >
              {t("取消", "Cancel")}
            </button>
          </div>
        </div>
      )}

      {confirmDiscard && (
        <div className="msg-warn" role="alert" style={{ marginTop: 0 }}>
          <p style={{ margin: "0 0 8px" }}>
            {t(
              "你有尚未保存的隐私设置更改，继续将放弃这些修改。",
              "You have unsaved privacy settings changes. Continuing will discard them.",
            )}
          </p>
          <div className="inline-actions">
            <button
              type="button"
              className="btn sm danger"
              onClick={onConfirmDiscard}
            >
              {t("放弃并关闭", "Discard changes")}
            </button>
            <button
              type="button"
              className="btn sm"
              onClick={onCancelDiscard}
            >
              {t("继续编辑", "Keep editing")}
            </button>
          </div>
        </div>
      )}
      </div>

      <div className="sys-pane-foot">
        <div style={{ marginRight: "auto" }}>
          {termPending ? (
            <span className="footnote" role="status">
              {t("请先确认或取消敏感词输入", "Confirm or cancel the pending term first")}
            </span>
          ) : noticeText ? (
            <span className="msg-success" role="status" style={{ margin: 0 }}>
              {noticeText}
            </span>
          ) : isDirty ? (
            <span style={{ fontSize: "12px", color: "var(--warn)" }} role="status">
              {t("有未保存更改", "Unsaved changes")}
            </span>
          ) : loaded && config.revision > 0 ? (
            <span className="footnote">{t("当前已生效", "Active")}</span>
          ) : null}
        </div>
        {loaded && (
          <button
            type="button"
            className="btn primary"
            disabled={busy || installBusy || termPending || !isDirty || (modelBlocking && model?.state === "unsupported")}
            onClick={handleSaveClick}
          >
            {busy
              ? t("保存中…", "Saving…")
              : modelBlocking && model?.state !== "unsupported"
                ? isDownloading
                  ? t("下载完成后自动启用", "Auto-enable after download")
                  : t("下载模型并启用", "Download model & enable")
                : t("保存更改", "Save changes")}
          </button>
        )}
      </div>
    </div>
  );
}
