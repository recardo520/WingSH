import { useEffect, useRef, useState } from "react";
import { desktopCall, errorText, type SkillChange, type SkillDiagnostic } from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { Modal } from "../../shared/ui/Modal";
import { UnifiedDiffView } from "../files/FileDiff";
import { translateBackendText, useI18n, message } from "../../shared/i18n";
import { isActionableSkill, skillOwner, useAISetupStore } from "./aiSetupStore";
import { useFeedbackStore } from "../../app/state/coreStore";

const toolIcons = import.meta.glob<string>("../../shared/assets/ai-tools/*.{svg,png}", {
  eager: true, query: "?url", import: "default",
});

type Review = { id: string; action: "update" | "remove"; change?: SkillChange; error?: string };

export function DiagnosticsPanel() {
  const { t, locale } = useI18n();
  const copyText = useFeedbackStore((s) => s.copyText);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const { data, error, loading, installing, installed, selected, rowErrors, toggle, setSelected, load, install, configure, applyChange } = useAISetupStore();
  const [showBuildIds, setShowBuildIds] = useState(false);
  const [showDiagnostics, setShowDiagnostics] = useState(false);
  const [showOthers, setShowOthers] = useState(false);
  const [expanded, setExpanded] = useState<string[]>([]);
  const [copyingTarget, setCopyingTarget] = useState("");
  const [review, setReview] = useState<Review | null>(null);
  const previewRequest = useRef(0);

  useEffect(() => {
    void load().catch(() => undefined);
    return () => { previewRequest.current++; };
  }, [load]);

  const busy = loading || Boolean(installing);
  const cliInPath = Boolean(data?.match && data.cli_source === "shell");
  const cliDirectory = data?.cli_path.replace(/[\\/][^\\/]+$/, "") ?? "";
  const windowsPath = /^(?:[A-Za-z]:[\\/]|\\\\)/.test(cliDirectory);
  const quotedDirectory = "'" + cliDirectory.replace(/'/g, windowsPath ? "''" : "'\\''") + "'";
  const pathCommand = windowsPath
    ? `$env:Path = ${quotedDirectory} + ';' + $env:Path`
    : `export PATH=${quotedDirectory}:"$PATH"`;
  const fishPathCommand = `fish_add_path -- ${quotedDirectory}`;
  const cliCommand = cliInPath || !data?.cli_path ? "wingsh"
    : (windowsPath ? "& " : "") + "'" + data.cli_path.replace(/'/g, windowsPath ? "''" : "'\\''") + "'";
  const testPrompt = (command: string) => t(
    "请使用本机的 wingsh 命令行工具执行 {command} 检查与 WingSH 桌面端的连接状态，然后列出当前项目可访问的服务器。",
    "Please use the local wingsh CLI to run {command} to check the connection to WingSH Desktop, then list the servers accessible to the current project.",
    { command },
  );
  const canTest = Boolean(data?.match && Object.values(data.skills).some((skill) => skill.current) && !installed?.path_error);
  const tools = Object.entries(data?.skills ?? {})
    .filter(([id]) => id !== "universal")
    .sort((a, b) => Number(b[1].detected) - Number(a[1].detected) || a[1].order - b[1].order);
  const detectedTools = tools.filter(([, skill]) => skill.detected);
  const otherTools = tools.filter(([, skill]) => !skill.detected);
  const installedDetectedCount = detectedTools.filter(([, skill]) => skill.current && skill.status !== "error" && !skill.error).length;
  const hasDetectedCheckErrors = detectedTools.some(([, skill]) => skill.status === "error" || Boolean(skill.error));
  const hasDetectedOperationErrors = detectedTools.some(([id, skill]) => Boolean(rowErrors[skillOwner(id, skill)]));
  const pendingDetectedIds = detectedTools
    .filter(([, skill]) => isActionableSkill(skill))
    .map(([id]) => id);
  const activeSelected = (selected ?? []).filter((id) =>
    id !== "universal" && isActionableSkill(data?.skills[id]) &&
    (data?.skills[id]?.detected || showOthers || detectedTools.length === 0),
  );
  const selectedCount = activeSelected.length;
  const universalSkill = data?.skills.universal;
  const globalSkillTestPrompt = t(
    "请检查你的全局共享 Skill 目录里是否有 WingSH，并确认当前会话能否将其作为 Skill 加载。若能加载，请按 Skill 执行 `{command} status`，报告加载结果和 WingSH 连接状态；否则说明原因及下一步。",
    "Check your global shared Skill directory for WingSH and confirm whether this chat can load it as a Skill. If it can, follow the Skill and run `{command} status`, then report the loading result and WingSH connection status. Otherwise, explain why and what to do next.",
    { command: cliCommand },
  );
  const universalError = rowErrors.universal?.message || universalSkill?.error || "";
  const universalNeedsReview = Boolean(universalSkill?.modified || universalError.includes("SKILL_REVIEW_REQUIRED"));
  const allPendingSelected = pendingDetectedIds.length > 0 && pendingDetectedIds.every((id) => activeSelected.includes(id));

  const copySkillSetup = async (id: string, toolName: string) => {
    setCopyingTarget(id);
    try {
      const prompt = await desktopCall("SkillSetupPrompt", id);
      await copyText(prompt, t("已复制 {tool} 的 WingSH Skill 文件和安装指令", "Copied WingSH Skill and setup instructions for {tool}", { tool: toolName }), `skill-setup:${id}`);
    } catch (cause) {
      pushToast(t("准备 {tool} 的安装指令失败：{error}", "Could not prepare setup instructions for {tool}: {error}", { tool: toolName, error: errorText(cause) }), "error");
    } finally {
      setCopyingTarget("");
    }
  };

  const installUniversalSkill = () => {
    if (universalSkill?.current) return;
    if (universalNeedsReview || rowErrors.universal?.action === "update") {
      void preview("universal", "update");
      return;
    }
    void configure(["universal"]);
  };

  const cliDotState = !data ? ""
    : data.cli_error ? "failed"
    : data.match && cliInPath ? "ready"
    : data.cli_path ? "running"
    : "";

  const singleTool = selectedCount === 1 ? data?.skills[activeSelected[0]] : undefined;
  const onlyRetry = singleTool && rowErrors[skillOwner(activeSelected[0], singleTool)]?.action === "install";
  const batchStatus = installing && installing !== "cli" ? t("正在配置…", "Configuring…")
    : error ? t("配置检查未通过", "Setup checks did not pass")
    : hasDetectedCheckErrors ? t("有工具检查失败", "Some tool checks failed")
    : hasDetectedOperationErrors ? t("有操作失败，请重试", "Some operations failed; retry")
    : detectedTools.length > 0 && installedDetectedCount === detectedTools.length
      ? t("已检测工具均已安装", "Skills installed for all detected tools")
      : pendingDetectedIds.length > 0 ? t("请选择要安装的工具", "Select tools to install") : "";

  const explainError = (value: string) => {
    if (value.includes("SKILL_REVIEW_REQUIRED")) return t("请查看更新并确认替换现有内容。", "Review the changes before replacing the existing content.");
    if (value.includes("SKILL_CHANGED")) return t("文件已变化，请重新查看后再操作。", "The file has changed. Refresh the preview before continuing.");
    if (value.includes("SKILL_SYMLINK")) return t("此 Skill 使用符号链接，请修改链接来源。", "This Skill is linked. Update its source directory.");
    if (value.includes("SKILL_CONFIG_DIRECTORY_NOT_ABSOLUTE")) return t("AI 工具的配置目录必须是绝对路径。", "The AI tool configuration directory must be an absolute path.");
    if (value.includes("SKILL_NOT_REGULAR_FILE")) return t("安装位置不是普通文件，请检查该路径。", "The installation path is not a regular file. Check the path.");
    if (value.includes("AI_SETUP_VERIFICATION_FAILED")) return t("安装后的检查未通过，请重新检查组件状态。", "Post-install checks failed. Re-check the component status.");
    return translateBackendText(value, locale);
  };

  const closeReview = () => { previewRequest.current++; setReview(null); };
  const preview = async (id: string, action: "update" | "remove") => {
    const request = ++previewRequest.current;
    setReview({ id, action });
    try {
      const change = await desktopCall("PreviewSkillChange", id);
      if (request === previewRequest.current) {
        useAISetupStore.setState((state) => ({ rowErrors: Object.fromEntries(Object.entries(state.rowErrors).filter(([key]) => key !== id)) }));
        setReview({ id, action, change });
      }
    } catch (error) {
      if (request === previewRequest.current) setReview({ id, action, error: errorText(error) });
    }
  };

  const toggleAllPending = () => {
    if (allPendingSelected) {
      setSelected(activeSelected.filter((id) => !pendingDetectedIds.includes(id)));
    } else {
      setSelected([...activeSelected, ...pendingDetectedIds]);
    }
  };

  const renderToolRow = (id: string, skill: SkillDiagnostic) => {
    const changeTarget = skillOwner(id, skill);
    const operationError = rowErrors[changeTarget];
    const failure = operationError?.message || skill.error;
    const needsReview = skill.modified || failure?.includes("SKILL_REVIEW_REQUIRED");
    const isExpanded = expanded.includes(id);
    const isInstalledCurrent = skill.current && skill.status !== "error" && !skill.error;
    const isGuided = skill.install_mode === "guided";
    const isSelectable = isActionableSkill(skill);
    const operationFailureLabel = operationError?.action === "remove" ? t("移除失败", "Removal failed")
      : operationError?.action === "update" ? t("更新失败", "Update failed") : t("安装失败", "Installation failed");
    const retryAction = operationError?.action === "remove" ? "remove"
      : operationError?.action === "update" ? "update" : undefined;
    const status = installing === changeTarget ? t("正在处理…", "Working…")
      : skill.status === "error" || skill.error ? t("检查失败", "Check failed")
      : isGuided ? t("由 AI 安装", "Install with AI")
      : skill.current ? t("已安装", "Installed")
      : needsReview ? t("有更新 · 需确认", "Update · review needed")
      : operationError ? operationFailureLabel
      : skill.status === "update" ? t("有更新", "Update available")
      : t("未安装", "Not installed");
    const statusTone = installing === changeTarget ? ""
      : failure || needsReview || skill.status === "update" ? "is-warn"
      : skill.current ? "is-ready"
      : "";
    const showActionButton = (!skill.current || Boolean(failure)) && skill.status !== "error";

    return (
      <div className="ai-tool-item" key={id} data-tool={id}>
        <div className="ai-tool-row">
          <label className={`ai-tool-select ${isSelectable && skill.status !== "error" ? "" : "is-static"}`}>
            {isInstalledCurrent || isGuided ? (
              <span className="ai-tool-check" aria-hidden="true" />
            ) : (
              <input
                type="checkbox"
                checked={activeSelected.includes(id)}
                disabled={busy || !isSelectable || skill.status === "error"}
                onChange={() => toggle(id)}
                aria-label={t("选择 {tool}", "Select {tool}", { tool: skill.name })}
              />
            )}
            <span className="ai-tool-icon">
              <img src={toolIcons[`../../shared/assets/ai-tools/${skill.icon}`]} width="20" height="20" alt="" />
            </span>
            <span className="ai-tool-identity">
              <span className="ai-tool-name">{skill.name}</span>
              {!skill.detected && (skill.detection_error || skill.config_found) && <span className="ai-tool-source">{skill.detection_error
                ? t("工具检测未完成", "Tool check incomplete") : t("发现配置", "Configuration found")}</span>}
              {(skill.current || skill.status === "update") && <span className="ai-tool-source">{skill.source === "global" ? t("全局", "Global") : t("专属", "Tool-specific")}</span>}
            </span>
          </label>
          <div className="ai-tool-right">
            <span className={`ai-tool-status ${statusTone}`} role="status">{status}</span>
            {isGuided ? (
              <button
                type="button"
                className="btn sm"
                disabled={busy || copyingTarget === changeTarget}
                aria-label={t("复制 {tool} Skill 安装指令", "Copy {tool} Skill setup instructions", { tool: skill.name })}
                onClick={() => void copySkillSetup(changeTarget, skill.name)}
              >
                {copyingTarget === changeTarget ? t("正在准备…", "Preparing…") : t("复制安装指令", "Copy setup instructions")}
              </button>
            ) : showActionButton && (
              <button
                type="button"
                className="btn sm"
                disabled={busy}
                aria-label={retryAction === "remove" ? t("重试移除 {tool} Skill", "Retry removing {tool} Skill", { tool: skill.name })
                  : retryAction === "update" ? t("重试更新 {tool} Skill", "Retry updating {tool} Skill", { tool: skill.name })
                  : t("安装或更新 {tool} Skill", "Install or update {tool} Skill", { tool: skill.name })}
                onClick={() => retryAction ? void preview(changeTarget, retryAction)
                  : needsReview ? void preview(changeTarget, "update") : void configure([id])}
              >
                {retryAction === "remove" ? t("重试移除", "Retry removal")
                  : retryAction === "update" ? t("重试更新", "Retry update")
                  : needsReview ? t("查看更新", "Review update") : failure ? t("重试", "Retry") : skill.status === "update" ? t("更新", "Update") : t("安装", "Install")}
              </button>
            )}
            {retryAction !== "remove" && (skill.current || skill.status === "update") && (
              <button type="button" className="btn plain sm danger" disabled={busy}
                aria-label={t("卸载 {tool} 的 WingSH Skill", "Uninstall WingSH Skill for {tool}", { tool: skill.name })}
                onClick={() => void preview(changeTarget, "remove")}>{t("卸载", "Uninstall")}</button>
            )}
            <button
              type="button"
              className="tb-icon ai-details-toggle"
              disabled={Boolean(installing)}
              aria-label={t("{tool} 安装详情", "{tool} installation details", { tool: skill.name })}
              aria-expanded={isExpanded}
              aria-controls={`ai-tool-details-${id}`}
              onClick={() => setExpanded((ids) => ids.includes(id) ? ids.filter((value) => value !== id) : [...ids, id])}
            >
              <Icon name="chevron" className="sm" />
            </button>
          </div>
        </div>
        {failure && <p className="ai-row-error" role="alert">{operationError && status !== operationFailureLabel
          ? t("{action}：{error}", "{action}: {error}", { action: operationFailureLabel, error: explainError(failure) })
          : explainError(failure)}</p>}
        <div className="ai-tool-details" id={`ai-tool-details-${id}`} hidden={!isExpanded}>
          {skill.detection_path && <>
            <p className="footnote">{skill.detection_source === "command" ? t("发现命令", "Command found")
              : skill.detection_source === "extension" ? t("发现编辑器扩展", "Editor extension found") : t("发现桌面应用", "Desktop application found")}</p>
            <code>{skill.detection_path}</code>
          </>}
          {skill.detection_error && <p className="msg-error" role="alert">{t("工具检测未完成：{error}", "Tool check incomplete: {error}", { error: skill.detection_error })}</p>}
          {!skill.detected && skill.config_found && <p className="footnote">{t("发现配置文件，尚未确认本机程序。", "Configuration files found; the local program has not been confirmed.")}</p>}
          {skill.path && <code>{skill.path}</code>}
          {id === "doubao" && (
            <p className="footnote">
              {t("豆包通过插件导入 Skill。导入说明不会配置本机 wingsh CLI，也不代表已能操作服务器。", "Doubao imports Skills through plugins. Importing this file does not connect the local wingsh CLI or confirm server access.")}
            </p>
          )}
          {!isGuided && (
            <button type="button" className="btn sm" disabled={busy || copyingTarget === changeTarget} onClick={() => void copySkillSetup(changeTarget, skill.name)}>
              {copyingTarget === changeTarget ? t("正在准备…", "Preparing…") : t("复制完整 Skill 给 AI 安装", "Copy full Skill for AI installation")}
            </button>
          )}
          {(skill.current || skill.status === "update") && (
            <div className="inline-actions">
              <button type="button" className="btn sm" disabled={busy} onClick={() => void preview(changeTarget, "update")}>{t("查看更新", "Review update")}</button>
            </div>
          )}
        </div>
      </div>
    );
  };

  return (
    <section className="page-wrap ai-setup-shell" aria-label={t("AI 接入", "AI Setup")}>
      <div className="sys-pane ai-setup-page">
        <header className="ai-setup-header" data-tour="ai-setup">
          <h1>{t("AI 接入", "AI Setup")}</h1>
          <button type="button" className="btn plain sm" disabled={busy} onClick={() => void load().catch(() => undefined)}>
            <Icon name="refresh" className="sm" />
            {loading ? t("正在检查…", "Checking…") : t("重新检查", "Re-check")}
          </button>
        </header>

        <section className="inset-group ai-cli" aria-label={t("命令行工具", "Command-line tool")} aria-busy={busy}>
          <div className="inset-row">
            <div className="inset-row-text">
              <div className="ai-cli-title">
                <span className={`sdot ${cliDotState}`} aria-hidden="true" />
                <h3>{t("命令行工具", "Command-line tool")}</h3>
                <code className="ai-cli-chip">wingsh</code>
              </div>
              <p className="inset-sub ai-cli-sub" role="status">
                {!data ? error ? t("检查失败，请重试。", "Check failed. Try again.") : t("正在检查本机配置…", "Checking local setup…")
                  : !data.cli_path ? t("尚未安装 wingsh CLI。", "The wingsh CLI is not installed.")
                  : data.cli_error ? t("CLI 检查失败，请查看错误详情。", "CLI check failed. Review the error details.")
                  : !data.match ? t("CLI 与桌面端版本不一致，需要更新。", "The CLI version differs from Desktop and needs an update.")
                  : cliInPath ? t("已安装 · PATH 已生效 · {ver}", "Installed · PATH verified · {ver}", { ver: data.desktop.app_version })
                  : t("已安装 · PATH 待配置", "Installed · PATH setup needed")}
              </p>
            </div>
            <button type="button" className="btn sm" disabled={busy || !data} onClick={() => void install("cli")}>
              {installing === "cli" || installing === "setup-cli" ? t("正在配置…", "Configuring…")
                : !data?.match ? t("安装 / 更新 CLI", "Install / Update CLI")
                : !cliInPath ? t("自动配置 PATH", "Configure PATH automatically") : t("更新 CLI", "Update CLI")}
            </button>
          </div>
        </section>

        {error && <p className="msg-error" role="alert">{explainError(error)}</p>}
        {installed?.path_error && installed.path_error !== error && <p className="msg-error" role="alert">{explainError(installed.path_error)}</p>}
        {data?.cli_error && <p className="msg-error" role="alert">{explainError(data.cli_error)}</p>}

        <section className="ai-skills" aria-label="WingSH Skill" aria-busy={busy}>
          <div className="ai-skills-head">
            <div className="ai-skills-title">
              <h3>WingSH Skill</h3>
            </div>
          </div>
          {loading && !data && <p className="footnote" role="status">{t("正在检查安装状态…", "Checking installation status…")}</p>}
          <div className="ai-universal-skill">
            <div className="ai-universal-head">
              <h4>{t("全局共享目录", "Global shared directory")}</h4>
              <span className={`ai-tool-status ${universalError ? "is-warn" : universalSkill?.current ? "is-ready" : universalSkill?.status === "update" ? "is-warn" : ""}`} role="status">
                {installing === "universal" ? t("正在处理…", "Working…")
                  : universalError ? t("操作失败", "Operation failed")
                  : universalSkill?.current ? t("已安装", "Installed")
                  : universalSkill?.status === "update" ? t("有更新", "Update available")
                  : t("未安装", "Not installed")}
              </span>
            </div>
            <code className="ai-universal-path">{universalSkill?.path || "~/.agents/skills/wingsh/SKILL.md"}</code>
            <div className="ai-universal-actions">
              {!universalSkill?.current && (
                <button type="button" className="btn sm" disabled={busy || !data || universalSkill?.status === "error"} onClick={installUniversalSkill}>
                  {universalNeedsReview ? t("查看更新", "Review update")
                    : universalSkill?.status === "update" ? t("更新", "Update")
                    : t("安装到全局共享目录", "Install globally")}
                </button>
              )}
              {(universalSkill?.current || universalSkill?.status === "update" || rowErrors.universal?.action === "remove") && (
                <button type="button" className="btn plain sm danger" disabled={busy}
                  aria-label={t("卸载全局 WingSH Skill", "Uninstall global WingSH Skill")}
                  onClick={() => void preview("universal", "remove")}>{rowErrors.universal?.action === "remove" ? t("重试卸载", "Retry uninstall") : t("卸载", "Uninstall")}</button>
              )}
            </div>
            <div className="ai-universal-help">
              <p className="footnote">{t("大多数支持 Skill 的 AI 工具可读取此目录，部分工具需要安装到专属目录。", "Most AI tools with Skill support can read this directory; some require their own directory.")}</p>
              {universalSkill?.current && (
                <button type="button" className="link-btn" disabled={busy}
                  onClick={() => void copyText(globalSkillTestPrompt, message("已复制全局 Skill 验证指令", "Copied global Skill verification prompt"))}>
                  <Icon name="copy" className="sm" />{t("复制验证指令给 AI", "Copy verification prompt for AI")}
                </button>
              )}
            </div>
            {universalError && <p className="msg-error" role="alert">{explainError(universalError)}</p>}
          </div>

          <div className="ai-tools-head">
            <div className="ai-install-scope">
              <h4>{t("工具专属目录", "Tool-specific directories")}</h4>
              {detectedTools.length > 0 && (
                <span className="ai-group-label">
                  {t("本机已检测到（{count}）", "Detected locally ({count})", { count: detectedTools.length })}
                </span>
              )}
            </div>
            <div className="ai-batch-actions">
              {pendingDetectedIds.length > 0 && (
                <button type="button" className="link-btn ai-group-action" disabled={busy} onClick={toggleAllPending}>
                  {allPendingSelected
                    ? t("取消全选", "Deselect all")
                    : t("全选未安装（{count}）", "Select uninstalled ({count})", { count: pendingDetectedIds.length })}
                </button>
              )}
              {selectedCount > 0 && !onlyRetry && !installing ? (
                <button type="button" className="btn primary sm" disabled={busy} onClick={() => void configure(activeSelected)}>
                  {t("安装到所选工具（{count}）", "Install to selected ({count})", { count: selectedCount })}
                </button>
              ) : (!onlyRetry || installing) && batchStatus && (
                <span className="ai-group-label" role="status">{batchStatus}</span>
              )}
            </div>
          </div>

          {detectedTools.length > 0 ? (
            <>
              <div className="inset-group ai-tool-list">
                {detectedTools.map(([id, skill]) => renderToolRow(id, skill))}
              </div>

              {otherTools.length > 0 && (
                <div className="inset-group ai-other-tools">
                  <button
                    type="button"
                    className="ai-collapse-head"
                    aria-expanded={showOthers}
                    aria-controls="ai-other-tools-list"
                    aria-label={t("其他支持的工具（{count}）", "Other supported tools ({count})", { count: otherTools.length })}
                    disabled={busy}
                    onClick={() => {
                      if (showOthers) setSelected(activeSelected.filter((id) => data?.skills[id]?.detected));
                      setShowOthers((value) => !value);
                    }}
                  >
                    <span className="ai-collapse-main">
                      <Icon name="chevron" className="sm" />
                      <span className="ai-collapse-title">
                        {t("其他支持的工具（{count}）", "Other supported tools ({count})", { count: otherTools.length })}
                      </span>
                      <span className="ai-collapse-summary">
                        {t("· 未确认本机程序", "· Local program not confirmed")}
                      </span>
                    </span>
                    <span className="ai-collapse-hint">{showOthers ? t("收起", "Hide") : t("展开", "Show")}</span>
                  </button>
                  <div id="ai-other-tools-list" hidden={!showOthers} className="ai-collapse-body">
                    <div className="ai-tool-list">
                      {otherTools.map(([id, skill]) => renderToolRow(id, skill))}
                    </div>
                  </div>
                </div>
              )}
            </>
          ) : otherTools.length > 0 ? (
            <div className="ai-tool-group">
              <div className="ai-group-head">
                <span className="ai-group-label">
                  {t("支持的工具（{count}）· 可按需安装 Skill", "Supported tools ({count}) · Install Skills as needed", { count: otherTools.length })}
                </span>
              </div>
              <div className="inset-group ai-tool-list">
                {otherTools.map(([id, skill]) => renderToolRow(id, skill))}
              </div>
            </div>
          ) : null}
          <div className="ai-custom-install">
            <span className="footnote">{t("没有你的工具？", "Don't see your tool?")}</span>
            <button type="button" className="link-btn" disabled={busy || copyingTarget === "generic"} onClick={() => void copySkillSetup("generic", t("当前 AI 工具", "this AI tool"))}>
              {copyingTarget === "generic" ? t("正在准备…", "Preparing…") : t("复制给 AI 安装", "Copy setup for AI")}
            </button>
          </div>
        </section>

        <section className={`inset-group ai-first-test ${canTest ? "" : "is-unavailable"}`} aria-label={t("首次测试", "First test")}>
          <div className="ai-first-test-body">
            <div className="ai-first-test-head">
              <div className="inset-row-text">
                <h3>{t("首次测试", "First test")}</h3>
                {canTest && <p className="inset-sub">{t("在对应项目目录打开已配置的 AI，再发送下面指令。", "Open a configured AI in your project directory, then send the prompt below.")}</p>}
              </div>
              {canTest && (
                <button
                  type="button"
                  className="btn sm"
                  disabled={busy || Boolean(error)}
                  onClick={() => void copyText(testPrompt(`\`${cliCommand} status\``), message("已复制给 AI 助手的接入指令", "Copied AI connection test prompt"))}
                >
                  <Icon name="copy" className="sm" />
                  {t("复制给 AI 的测试指令", "Copy test prompt for AI")}
                </button>
              )}
            </div>
            {canTest ? (
              <>
                <div className="ai-prompt-box" aria-label={t("测试指令预览", "Test prompt preview")}>{testPrompt(`${cliCommand} status`)}</div>
                {!cliInPath && <p className="footnote">{t("PATH 尚未验证，测试指令使用完整路径。", "PATH is not verified; the prompt uses the full CLI path.")}</p>}
              </>
            ) : (
              <p className="footnote">{t("安装 CLI 和至少一个工具的 Skill 后即可测试。", "Install the CLI and a Skill for at least one tool to test the connection.")}</p>
            )}
          </div>
        </section>

        <section className="inset-group ai-setup-diag" aria-label={t("组件与诊断", "Components & diagnostics")}>
          <button
            type="button"
            className="ai-collapse-head ai-diag-toggle"
            aria-expanded={showDiagnostics}
            aria-controls="ai-setup-diagnostics"
            aria-label={t("组件与诊断", "Components & diagnostics")}
            onClick={() => setShowDiagnostics((value) => !value)}
          >
            <span className="ai-collapse-main">
              <Icon name="chevron" className="sm" />
              <span className="ai-collapse-title">{t("组件与诊断", "Components & diagnostics")}</span>
            </span>
            {data && (
              <span className="ai-collapse-hint mono">
                {t("{ver} · 协议 {proto}", "{ver} · Protocol {proto}", {
                  ver: data.desktop.app_version,
                  proto: data.desktop.protocol_version,
                })}
              </span>
            )}
          </button>

          <div id="ai-setup-diagnostics" hidden={!showDiagnostics} className="ai-collapse-body">
            {data && (
              <>
                <div className="inset-row">
                  <span className="muted">{t("CLI 路径", "CLI path")}</span>
                  <code style={{ fontSize: "11.5px", overflowWrap: "anywhere" }}>
                    {data.cli_path || t("未安装到 PATH", "Not found in PATH")}
                  </code>
                </div>
                <div className="inset-row">
                  <span className="muted">{t("发现来源", "Detected from")}</span>
                  <span>
                    {data.cli_source === "shell"
                      ? t("用户 Shell（已验证）", "User shell (verified)")
                      : data.cli_source === "path"
                        ? t("桌面进程 PATH", "Desktop process PATH")
                        : data.cli_source === "common_install"
                          ? t("CLI 安装目录", "CLI install directory")
                          : t("未检测到", "Not detected")}
                  </span>
                </div>
                <div className="inset-row">
                  <span className="muted">{t("版本", "Version")}</span>
                  <span className="mono" style={{ fontSize: "12px" }}>
                    {data.match
                      ? t("{ver} · 协议 {proto}（一致）", "{ver} · Protocol {proto} (matched)", {
                          ver: data.desktop.app_version,
                          proto: data.desktop.protocol_version,
                        })
                      : t("桌面 {desk} · CLI {cli}", "Desktop {desk} · CLI {cli}", {
                          desk: data.desktop.app_version,
                          cli: data.cli.app_version || t("未检测到", "Not detected"),
                        })}
                  </span>
                </div>
                <div className="inset-row">
                  <span className="muted">{t("本地数据目录", "Local data directory")}</span>
                  <code style={{ fontSize: "11.5px", overflowWrap: "anywhere" }}>
                    {data.data_dir}
                  </code>
                </div>

                {!cliInPath && cliDirectory && (
                  <div className="inset-block">
                    <div className="ai-diag-inline-head">
                      <strong>{t("命令行 PATH 尚未验证", "Shell PATH not verified")}</strong>
                      <button
                        type="button"
                        className="btn sm"
                        disabled={Boolean(installing)}
                        onClick={() => void install("cli")}
                      >
                        {installing === "cli" ? t("正在配置…", "Configuring…") : t("自动配置 PATH", "Configure PATH automatically")}
                      </button>
                    </div>
                    {data.shell_error && (
                      <p className="footnote" style={{ overflowWrap: "anywhere" }}>
                        {translateBackendText(data.shell_error, locale)}
                      </p>
                    )}
                    <details className="disclosure ai-diag-subdisclosure">
                      <summary>
                        <span>{t("手动配置（高级）", "Manual setup (advanced)")}</span>
                        <Icon name="chevron" className="sm" />
                      </summary>
                      <div className="disclosure-body">
                        <p className="footnote">{t("以下命令只对当前终端生效。", "This command applies only to the current terminal.")}</p>
                        <code style={{ display: "block", marginTop: "6px", overflowWrap: "anywhere" }}>{pathCommand}</code>
                        <div className="inline-actions" style={{ marginTop: "8px" }}>
                          <button
                            type="button"
                            className="btn sm"
                            onClick={() => void copyText(pathCommand, message("已复制 PATH 配置命令", "Copied PATH command"))}
                          >
                            <Icon name="copy" className="sm" />
                            {windowsPath
                              ? t("复制 PATH 命令（PowerShell）", "Copy PATH command (PowerShell)")
                              : t("复制 PATH 命令（zsh / bash）", "Copy PATH command (zsh / bash)")}
                          </button>
                          {!windowsPath && (
                            <button
                              type="button"
                              className="btn sm"
                              onClick={() => void copyText(fishPathCommand, message("已复制 fish PATH 配置命令", "Copied fish PATH command"))}
                            >
                              {t("复制 PATH 命令（fish）", "Copy PATH command (fish)")}
                            </button>
                          )}
                        </div>
                      </div>
                    </details>
                  </div>
                )}

                {installed && (
                  <div className="inset-block">
                    <div className="msg-notice" role="status" style={{ margin: 0 }}>
                      <p>{translateBackendText(installed.notice, locale)}</p>
                      <code style={{ overflowWrap: "anywhere" }}>{installed.path}</code>
                      {installed.path_backups?.length ? (
                        <details className="disclosure" style={{ marginTop: "6px" }}>
                          <summary>
                            <span>{t("原 PATH 配置备份", "Previous PATH configuration backups")}</span>
                            <Icon name="chevron" className="sm" />
                          </summary>
                          {installed.path_backups.map((path) => (
                            <p key={path}><code style={{ overflowWrap: "anywhere" }}>{path}</code></p>
                          ))}
                        </details>
                      ) : null}
                    </div>
                    {installed.path_configured && data.match && (
                      <p className="footnote">
                        {t("PATH 已配置并通过新 Shell 验证；已打开的终端和 AI 工具需重新打开后使用更新的环境。", "PATH is configured and verified in a new shell. Reopen existing terminals and AI tools to use the updated environment.")}
                      </p>
                    )}
                    {!data.match && (
                      <p className="footnote">
                        {t("安装后仍未检测到匹配的 CLI，请检查上方 CLI 路径与终端 PATH，其他位置的旧版本可能优先被调用。", "Still no matching CLI detected after installation. Check the CLI path and your shell PATH above—an older binary elsewhere may take precedence.")}
                      </p>
                    )}
                  </div>
                )}

                <div className="inset-block ai-diag-footer">
                  <div className="inline-actions">
                    <button type="button" className="btn sm" disabled={Boolean(installing)} onClick={() => void install("cli")}>
                      {installing === "cli" ? t("正在安装…", "Installing…") : t("安装 / 更新 CLI", "Install / Update CLI")}
                    </button>
                  </div>

                  <button
                    type="button"
                    className="btn plain sm ai-build-toggle"
                    onClick={() => setShowBuildIds((v) => !v)}
                  >
                    {showBuildIds ? t("收起构建标识", "Hide build IDs") : t("构建标识", "Build IDs")}
                  </button>
                </div>

                {showBuildIds && (
                  <div className="inset-block ai-build-details">
                    <div className="ai-build-grid mono">
                      <span>{t("桌面构建：", "Desktop build: ")}<code>{data.desktop.build_id}</code></span>
                      <span>{t("CLI 构建：", "CLI build: ")}<code>{data.cli.build_id || t("未获取到", "Unavailable")}</code></span>
                    </div>
                    {data.cli_error && (
                      <p className="footnote mono" style={{ overflowWrap: "anywhere" }}>
                        {t("原始错误：", "Raw error: ")}{translateBackendText(data.cli_error, locale)}
                      </p>
                    )}
                  </div>
                )}
              </>
            )}
          </div>
        </section>
      </div>
      {review && <Modal title={review.action === "remove" ? t("卸载 WingSH Skill", "Uninstall WingSH Skill") : t("更新 WingSH Skill", "Update WingSH Skill")} close={closeReview} busy={Boolean(installing)} size="lg">
        <div className="dialog-body ai-skill-review">
          <h3>{data?.skills[review.id]?.name}</h3>
          {review.change ? <>
            <code>{review.change.path}</code>
            {review.action === "remove" ? <p>{review.id === "universal" ? t("卸载这份全局 Skill 后，使用它的工具将不再从这里加载。各工具专属目录中的 Skill 会保留。", "Uninstalling this global Skill removes it for tools using this location. Tool-specific copies are kept.") : t("卸载此工具专属目录中的 WingSH Skill。全局目录和其他文件会保留。", "Uninstall WingSH Skill from this tool’s directory. Keep the global copy and other files.")}</p>
              : <UnifiedDiffView before={review.change.existing} after={review.change.proposed} compact />}
          </> : !review.error && <p role="status">{t("正在读取文件…", "Reading the file…")}</p>}
          {(review.error || rowErrors[review.id]) && <p className="msg-error" role="alert">{explainError(review.error || rowErrors[review.id].message)}</p>}
        </div>
        <div className="dialog-foot">
          <button type="button" className="btn" disabled={Boolean(installing)} onClick={closeReview}>{t("取消", "Cancel")}</button>
          {(review.error || rowErrors[review.id]?.message.includes("SKILL_CHANGED")) && <button type="button" className="btn" disabled={busy} onClick={() => void preview(review.id, review.action)}>{t("重新读取", "Refresh preview")}</button>}
          <button type="button" className={`btn ${review.action === "remove" ? "danger" : "primary"}`} disabled={busy || !review.change || Boolean(review.error) || Boolean(rowErrors[review.id]?.message.includes("SKILL_CHANGED"))} onClick={async () => {
            if (review.change && await applyChange(review.id, review.action, review.change.sha256)) closeReview();
          }}>{installing ? t("正在处理…", "Working…") : review.action === "remove" ? t("确认卸载", "Uninstall") : t("确认更新", "Update")}</button>
        </div>
      </Modal>}
    </section>
  );
}
