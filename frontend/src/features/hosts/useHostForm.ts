import { useCallback, useEffect, useRef, useState } from "react";
import {
  desktopCall,
  adaptHost,
  type HostInput,
  errorText,
  type AgentKey,
  type AuthMethod,
  type Host,
  type PrivateKeyInspection,
  type SSHSettings,
  type Workspace,
} from "../../api";
import {
  useHostConnectionTest,
} from "./HostConnectionTestPanel";

import { useProxyForm } from "./useProxyForm";
import { ALL_INSPECT_KINDS } from "./hostFormOptions";
import { parseSSHCommand } from "./parseSSHCommand";
import { message, useMessageState, useI18n } from "../../shared/i18n";

const utf8 = new TextEncoder();

export function useHostForm({
  initial,
  defaultJumpHostID = "",
  initialWorkspaceID = "",
  hosts,
  workspaces = [],
  close,
  save,
  onImported,
  onCredentialsChanged,
  onDeleted,
}: {
  initial?: Host;
  defaultJumpHostID?: string;
  initialWorkspaceID?: string;
  hosts: Host[];
  workspaces?: Workspace[];
  close: () => void;
  save: (input: HostInput, rememberSecret: boolean) => Promise<void>;
  onImported?: (host: Host) => Promise<void>;
  onCredentialsChanged?: () => Promise<void>;
  onDeleted?: () => Promise<void>;
}) {
  const { t } = useI18n();
  const initialJumpValid = Boolean(
    !initial &&
      defaultJumpHostID &&
      hosts.some((h) => h.id === defaultJumpHostID && !h.jump_host_id && !h.proxy_version),
  );
  const [workspaceIDs, setWorkspaceIDs] = useState<string[]>(() => {
    if (initial) {
      return workspaces
        .filter((w) => w.host_ids.includes(initial.id))
        .map((w) => w.id);
    }
    const next = new Set<string>();
    if (initialJumpValid) {
      for (const w of workspaces) {
        if (w.host_ids.includes(defaultJumpHostID)) next.add(w.id);
      }
    }
    if (initialWorkspaceID && workspaces.some((w) => w.id === initialWorkspaceID)) {
      next.add(initialWorkspaceID);
    }
    return [...next];
  });
  const [targetName, setTargetName] = useState(initial?.name ?? "");
  const [address, setAddress] = useState(initial?.address ?? "");
  const [port, setPort] = useState(String(initial?.port ?? 22));
  const [user, setUser] = useState(initial?.user ?? "");
  const [password, setPassword] = useState("");
  const secretInputRef = useRef<HTMLInputElement>(null);
  const [quickPasteOpen, setQuickPasteOpen] = useState(false);
  const [quickPaste, setQuickPaste] = useState("");
  const [quickPasteNote, setQuickPasteNote] = useMessageState();
  const [addressPasteNote, setAddressPasteNote] = useMessageState();
  const quickPasteInputRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (quickPasteOpen) quickPasteInputRef.current?.focus();
  }, [quickPasteOpen]);
  const cancelTestRef = useRef<(() => Promise<void>) | null>(null);
  const [error, setError] = useMessageState();
  const errorRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (error) errorRef.current?.scrollIntoView({ block: "nearest" });
  }, [error]);
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [secretBusy, setSecretBusy] = useState(false);
  const [secretNotice, setSecretNotice] = useMessageState();
  const [policy, setPolicy] = useState<Host["policy"]>(
    initial?.policy ?? "auto",
  );
  const [allowAIAutoConnect, setAllowAIAutoConnect] = useState(
    initial ? Boolean(initial.allow_ai_auto_connect) : true,
  );
  const [production, setProduction] = useState(Boolean(initial?.production));
  const [inspectAllow, setInspectAllow] = useState<string[]>(
    initial ? (initial.inspect_allow ?? []) : [...ALL_INSPECT_KINDS],
  );
  const nonProductionChoices = useRef<{
    policy?: Host["policy"];
    inspectAllow?: string[];
  } | null>(null);

  const [authMethod, setAuthMethod] = useState<AuthMethod>(
    initial?.auth_method || "password",
  );
  const [privateKeyPath, setPrivateKeyPathValue] = useState(
    initial?.private_key_path ?? "",
  );
  const [privateKeySourceMode, setPrivateKeySourceModeValue] = useState<
    "file" | "paste"
  >(initial?.private_key_stored && !initial?.private_key_path ? "paste" : "file");
  const [privateKeyContent, setPrivateKeyContentValue] = useState("");
  const [replacePrivateKey, setReplacePrivateKey] = useState(false);
  const [privateKeySelection, setPrivateKeySelection] = useState(0);
  const [privateKeyInfo, setPrivateKeyInfo] =
    useState<PrivateKeyInspection | null>(null);
  const [privateKeyError, setPrivateKeyError] = useMessageState();
  const [privateKeyBusy, setPrivateKeyBusy] = useState(false);
  const [privateKeyNotice, setPrivateKeyNotice] = useMessageState();
  const privateKeyInspectionVersion = useRef(0);

  const invalidatePrivateKeyInspection = () => {
    privateKeyInspectionVersion.current++;
    setPrivateKeyInfo(null);
    setPrivateKeyError("");
    setPrivateKeyNotice("");
  };
  const setPrivateKeyPath = (value: string) => {
    invalidatePrivateKeyInspection();
    setPrivateKeyPathValue(value);
  };
  const setPrivateKeyContent = (value: string) => {
    invalidatePrivateKeyInspection();
    setPrivateKeyContentValue(value);
  };
  const setPrivateKeySourceMode = (value: "file" | "paste") => {
    if (value === privateKeySourceMode) return;
    invalidatePrivateKeyInspection();
    setPrivateKeySourceModeValue(value);
  };
  useEffect(() => () => { privateKeyInspectionVersion.current++; }, []);
  const [agentSocket, setAgentSocket] = useState(initial?.agent_socket ?? "");
  const [agentFingerprint, setAgentFingerprint] = useState(
    initial?.agent_fingerprint ?? "",
  );
  const [discoveredAgents, setDiscoveredAgents] = useState<
    { name: string; path: string; error?: string }[]
  >([]);
  const [agentDiscoveryError, setAgentDiscoveryError] = useMessageState();
  const [agentKeys, setAgentKeys] = useState<AgentKey[]>([]);
  const [agentLoading, setAgentLoading] = useState(false);
  const [agentError, setAgentError] = useMessageState();

  const [jumpHostID, setJumpHostID] = useState(
    initial
      ? (initial.jump_host_id ?? "")
      : initialJumpValid
        ? defaultJumpHostID
        : "",
  );
  const proxy = useProxyForm(initial, address, port, user);
  const [connectionMode, setConnectionMode] = useState<"direct" | "jump" | "proxy">(() =>
    initial?.proxy_version ? "proxy" :
    (initial ? Boolean(initial.jump_host_id) : initialJumpValid)
      ? "jump"
      : "direct",
  );
  const [channelBudget, setChannelBudget] = useState(
    initial?.channel_budget ? String(initial.channel_budget) : "",
  );
  const [rememberSecret, setRememberSecret] = useState(
    initial?.credential_status !== "session",
  );

  const [khPath, setKhPathValue] = useState("");
  const [khFingerprint, setKhFingerprintValue] = useState("");
  const [khBusy, setKhBusy] = useState(false);
  const [khStatus, setKhStatus] = useMessageState();
  const [khError, setKhError] = useMessageState();
  const setKhPath = (value: string) => {
    setKhPathValue(value);
    setKhStatus("");
    setKhError("");
  };
  const setKhFingerprint = (value: string) => {
    setKhFingerprintValue(value);
    setKhStatus("");
    setKhError("");
  };
  const [picking, setPicking] = useState<"" | "private_key" | "known_hosts">("");

  const forgetSavedPrivateKey = async () => {
    if (!initial) return;
    setPrivateKeyBusy(true);
    setError("");
    setPrivateKeyError("");
    setPrivateKeyNotice("");
    try {
      await desktopCall("ForgetAuthenticationPrivateKey", initial.id);
      setPrivateKeyPath("");
      setPrivateKeyContent("");
      setReplacePrivateKey(false);
      await onCredentialsChanged?.();
      setPrivateKeyNotice(
        message(
          "已清除该主机保存在 WingSH 本地库的私钥，请重新导入文件或粘贴私钥。",
          "Cleared the private key saved in WingSH local storage for this host. Import a file or paste a key again.",
        ),
      );
    } catch (err) {
      setPrivateKeyError(errorText(err));
    } finally {
      setPrivateKeyBusy(false);
    }
  };

  const forgetSavedSecret = async () => {
    if (!initial) return;
    setSecretBusy(true);
    setError("");
    setSecretNotice("");
    try {
      await desktopCall("ForgetAuthenticationSecret", initial.id);
      setPassword("");
      await onCredentialsChanged?.();
      setSecretNotice(
        message(
          "已忘记该主机的密码或私钥口令，下次连接时需重新提供。",
          "Forgot the password or key passphrase for this host. You will need to provide it on the next connection.",
        ),
      );
    } catch (err) {
      setError(errorText(err));
    } finally {
      setSecretBusy(false);
    }
  };

  const pickFile = async (purpose: "private_key" | "known_hosts") => {
    setPicking(purpose);
    try {
      const current =
        purpose === "private_key" ? privateKeyPath.trim() : khPath.trim();
      const chosen = await desktopCall("PickSSHFile", purpose, current);
      if (chosen) {
        if (purpose === "private_key") {
          setError("");
          setPrivateKeySourceMode("file");
          setPrivateKeyPath(chosen);
          setReplacePrivateKey(true);
          setPrivateKeySelection((value) => value + 1);
          setPrivateKeyContent("");
          setDirty(true);
          const version = privateKeyInspectionVersion.current;
          try {
            const inspected = await desktopCall(
              "InspectPrivateKeyFile",
              chosen,
            );
            if (version === privateKeyInspectionVersion.current) {
              setPrivateKeyInfo(inspected);
            }
          } catch (inspectErr) {
            if (version === privateKeyInspectionVersion.current) {
              setPrivateKeyError(errorText(inspectErr));
            }
          }
        } else {
          setKhPath(chosen);
        }
      }
    } catch (err) {
      if (purpose === "private_key") setPrivateKeyError(errorText(err));
      else setKhError(errorText(err));
    } finally {
      setPicking("");
    }
  };

  const dependentHosts = initial
    ? hosts.filter((h) => h.jump_host_id === initial.id)
    : [];
  const isUsedAsJump = dependentHosts.length > 0;
  const jumpCandidates = hosts.filter(
    (h) => h.id !== initial?.id && !h.jump_host_id && !h.proxy_version,
  );
  const effectiveJumpHostID =
    isUsedAsJump || connectionMode !== "jump" ? "" : jumpHostID;
  const selectedJumpHost = effectiveJumpHostID
    ? jumpCandidates.find((h) => h.id === effectiveJumpHostID)
    : undefined;
  const viaJump = Boolean(selectedJumpHost);
  const needsSecretField =
    authMethod === "" ||
    authMethod === "password" ||
    authMethod === "private_key";

  const loadAgentKeys = async () => {
    setAgentLoading(true);
    setAgentError("");
    try {
      const keys = await desktopCall("ListAgentKeys", agentSocket.trim());
      setAgentKeys(keys ?? []);
      if (!keys?.length) {
        setAgentError(
          message(
            "当前 SSH Agent 中没有可用公钥。",
            "No public keys available in the current SSH Agent.",
          ),
        );
      }
    } catch (err) {
      setAgentError(errorText(err));
    } finally {
      setAgentLoading(false);
    }
  };

  const importKnownHost = async () => {
    if (!initial) return;
    if (!khPath.trim() || !khFingerprint.trim()) {
      setKhError(
        message(
          "请填写 known_hosts 文件路径和要锁定的 SHA256 指纹。",
          "Enter the known_hosts file path and the SHA256 fingerprint to pin.",
        ),
      );
      return;
    }
    setKhBusy(true);
    setKhError("");
    setKhStatus("");
    try {
      const updated = await desktopCall(
        "ImportKnownHost",
        initial.id,
        khPath.trim(),
        khFingerprint.trim(),
      );
      setKhStatus(
        message("已导入并锁定指纹：{fingerprint}", "Imported and pinned fingerprint: {fingerprint}", {
          fingerprint: updated.fingerprint,
        }),
      );
      if (onImported) await onImported(adaptHost(updated));
    } catch (err) {
      setKhError(errorText(err));
    } finally {
      setKhBusy(false);
    }
  };

  // SaveHost validates UTF-8 byte lengths after trimming these three fields.
  const hostName = targetName.trim();
  const hostAddress = address.trim();
  const hostUser = user.trim();
  const hostPort = Number(port);
  const fieldErrors = {
    name: !hostName ? t("请输入名称", "Enter a name")
      : utf8.encode(hostName).length > 100 ? t("名称不能超过 100 字节", "Use at most 100 bytes for the name") : undefined,
    address: !hostAddress ? t("请输入 SSH 地址", "Enter an SSH address")
      : utf8.encode(hostAddress).length > 255 ? t("SSH 地址不能超过 255 字节", "Use at most 255 bytes for the SSH address")
      : /^-|[\0\r\n /\\]/.test(hostAddress) ? t("请输入有效的 SSH 地址", "Enter a valid SSH address") : undefined,
    port: !Number.isInteger(hostPort) || hostPort < 1 || hostPort > 65535
      ? t("端口须为 1 到 65535 的整数", "Enter a port from 1 to 65535") : undefined,
    user: !hostUser ? t("请输入远端用户", "Enter a remote user")
      : /[\0\r\n]/.test(hostUser) ? t("请输入有效的远端用户", "Enter a valid remote user") : undefined,
  };

  const buildHostInput = useCallback(() => {
    const budgetNum = channelBudget.trim() ? Number(channelBudget.trim()) : 0;
    const pastedKey =
      authMethod === "private_key" && privateKeySourceMode === "paste"
        ? privateKeyContent.trim()
        : "";
    const ssh: SSHSettings = {
      auth_method: authMethod || "password",
      private_key_path:
        authMethod === "private_key" && !pastedKey ? privateKeyPath.trim() : "",
      agent_socket: authMethod === "agent" ? agentSocket.trim() : "",
      agent_fingerprint:
        authMethod === "agent" ? agentFingerprint.trim() : "",
      jump_host_id: effectiveJumpHostID,
      proxy_version: initial?.proxy_version,
      proxy_trusted: initial?.proxy_trusted,
      channel_budget:
        Number.isFinite(budgetNum) && budgetNum > 0 ? budgetNum : 0,
    };
    return {
      id: initial?.id ?? "",
      proxy: connectionMode === "proxy" ? proxy.input : undefined,
      remove_proxy: Boolean(initial?.proxy_version && connectionMode !== "proxy"),
      name: hostName,
      address: hostAddress,
      port: hostPort,
      user: hostUser,
      password: needsSecretField ? password : "",
      private_key: pastedKey,
      replace_private_key:
        authMethod === "private_key" &&
        privateKeySourceMode === "file" &&
        replacePrivateKey,
      policy,
      allow_ai_auto_connect: allowAIAutoConnect,
      inspect_allow: inspectAllow,
      production,
      ssh,
      workspace_ids: workspaceIDs,
    };
  }, [
    channelBudget,
    authMethod,
    privateKeySourceMode,
    privateKeyContent,
    privateKeyPath,
    replacePrivateKey,
    agentSocket,
    agentFingerprint,
    effectiveJumpHostID,
    connectionMode,
    proxy.input,
    initial?.proxy_version,
    initial?.proxy_trusted,
    initial?.id,
    hostName,
    hostAddress,
    hostPort,
    hostUser,
    needsSecretField,
    password,
    policy,
    allowAIAutoConnect,
    inspectAllow,
    production,
    workspaceIDs,
  ]);

  const testDisabled = busy || (connectionMode === "proxy" && (proxy.loading || !proxy.input.review)) ||
    Boolean(fieldErrors.address || fieldErrors.port || fieldErrors.user);
  const connectionTest = useHostConnectionTest({
    buildHostInput,
    disabled: testDisabled,
    resetToken: privateKeySelection,
    cancelTestRef,
  });

  const applyParsedSSH = (raw: string): ReturnType<typeof message> | null => {
    const parsed = parseSSHCommand(raw);
    if (!parsed) return null;
    if (parsed.address) setAddress(parsed.address);
    if (parsed.port) setPort(parsed.port);
    if (parsed.user) setUser(parsed.user);
    if (parsed.privateKeyPath) {
      setAuthMethod("private_key");
      setPrivateKeySourceMode("file");
      setPrivateKeyPath(parsed.privateKeyPath);
      setReplacePrivateKey(true);
      setPrivateKeySelection((value) => value + 1);
      setPrivateKeyContent("");
    }
    let note = message(
      "已自动填充连接信息，请核对后测试或保存。",
      "Connection details filled. Review before testing or saving.",
    );
    if (parsed.jump && !isUsedAsJump) {
      const jumpToken = parsed.jump.split(",")[0].trim();
      const jumpAddr = jumpToken.includes("@")
        ? jumpToken.split("@").pop()!
        : jumpToken;
      const matchedJump = jumpCandidates.find(
        (h) =>
          h.name === jumpToken || h.address === jumpAddr || h.name === jumpAddr,
      );
      if (matchedJump) {
        setConnectionMode("jump");
        setJumpHostID(matchedJump.id);
        note = message(
          "已自动填充连接信息，并已匹配跳板机「{name}」，请核对后测试或保存。",
          "Connection details filled and matched jump host \"{name}\". Review before testing or saving.",
          { name: matchedJump.name },
        );
      } else {
        note = message(
          "已自动填充连接信息（命令中的跳板机「{jump}」尚未添加到主机列表，请按需先添加直连跳板），请核对后测试或保存。",
          "Connection details filled (jump host \"{jump}\" is not in your host list yet—add it as a direct host first if needed). Review before testing or saving.",
          { jump: jumpToken },
        );
      }
    }
    if (!targetName.trim() && parsed.address) {
      setTargetName(parsed.address);
    }
    setDirty(true);
    return note;
  };

  const applyQuickPaste = () => {
    setAddressPasteNote("");
    const note = applyParsedSSH(quickPaste);
    if (!note) {
      setQuickPasteNote(
        message(
          "未能识别连接地址，示例：ssh root@192.168.1.10 -p 2222",
          "Could not recognize a connection address. Example: ssh root@192.168.1.10 -p 2222",
        ),
      );
      return;
    }
    setQuickPaste("");
    setQuickPasteNote(note);
  };

  const trySmartAddressPaste = (raw: string): boolean => {
    const text = raw.trim();
    const looksLikeSSH =
      /^\s*ssh\s+/i.test(text) ||
      text.startsWith("ssh://") ||
      text.includes("@") ||
      /:\d{1,5}(?:\s|$)/.test(text);
    if (!looksLikeSSH) return false;
    const note = applyParsedSSH(text);
    if (!note) return false;
    setQuickPasteNote("");
    setAddressPasteNote(note);
    return true;
  };

  const modalTitle = initial
    ? t("配置主机 · {name}", "Edit Host · {name}", { name: initial.name })
    : selectedJumpHost
      ? t("通过「{name}」添加目标", "Add Target via \"{name}\"", { name: selectedJumpHost.name })
      : t("添加主机", "Add Host");

  const advancedSummary = t("并发通道 {count}", "Max channels: {count}", {
    count: channelBudget.trim() || "6",
  });

  return {
    fieldErrors,
    workspaceIDs,
    setWorkspaceIDs,
    targetName,
    setTargetName,
    address,
    setAddress,
    port,
    setPort,
    user,
    setUser,
    password,
    setPassword,
    secretInputRef,
    quickPasteOpen,
    setQuickPasteOpen,
    quickPaste,
    setQuickPaste,
    quickPasteNote,
    setQuickPasteNote,
    addressPasteNote,
    setAddressPasteNote,
    quickPasteInputRef,
    cancelTestRef,
    error,
    setError,
    errorRef,
    busy,
    setBusy,
    dirty,
    setDirty,
    secretBusy,
    secretNotice,
    policy,
    setPolicy,
    allowAIAutoConnect,
    setAllowAIAutoConnect,
    production,
    setProduction,
    inspectAllow,
    setInspectAllow,
    nonProductionChoices,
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
    privateKeyError,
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
    jumpHostID,
    setJumpHostID,
    connectionMode,
    setConnectionMode,
    channelBudget,
    setChannelBudget,
    rememberSecret,
    setRememberSecret,
    khPath,
    setKhPath,
    khFingerprint,
    setKhFingerprint,
    khBusy,
    khStatus,
    khError,
    picking,
    forgetSavedPrivateKey,
    forgetSavedSecret,
    pickFile,
    dependentHosts,
    isUsedAsJump,
    jumpCandidates,
    proxy,
    selectedJumpHost,
    viaJump,
    needsSecretField,
    loadAgentKeys,
    importKnownHost,
    buildHostInput,
    testDisabled,
    connectionTest,
    applyQuickPaste,
    trySmartAddressPaste,
    modalTitle,
    advancedSummary,
    initial,
    hosts,
    workspaces,
    close,
    save,
    onDeleted
  };
}

export type HostFormModel = ReturnType<typeof useHostForm>;
export type HostFormProps = Parameters<typeof useHostForm>[0];
