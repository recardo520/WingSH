import { FormField, Toolbar } from "../../shared/patterns";
import { Button, ButtonBase, Input } from "../../shared/ui/Controls";
import { useEffect, useMemo, useRef, useState, type MutableRefObject } from "react";
import {
  desktopCall,
  adaptConnectionTest,
  type HostInput,
  errorText,
  type Host,
  type TestConnectionResult,
} from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { message, backendMessage, useMessageState, translateBackendText, useI18n } from "../../shared/i18n";
import { useCoreDataStore, useFeedbackStore } from "../../app/state/coreStore";

type TestAction = "run" | "cancel" | "cancel-tray";

export interface HostConnectionTestController {
  pending: TestAction | null;
  busy: boolean;
  isActive: boolean;
  current: TestConnectionResult | null;
  notice: string;
  error: string;
  secretInput: string;
  setSecretInput: (value: string) => void;
  mfaAnswers: string[];
  setMfaAnswers: (value: string[]) => void;
  hasTrayContent: boolean;
  startTest: () => Promise<void>;
  cancelTest: (source?: "cancel" | "cancel-tray") => Promise<void>;
  acceptTrust: () => Promise<void>;
  submitSecret: () => Promise<void>;
  submitMfa: () => Promise<void>;
  dismissResult: () => void;
}

export function useHostConnectionTest({
  buildHostInput,
  disabled,
  resetToken = 0,
  onTestingChange,
  cancelTestRef,
}: {
  buildHostInput: () => HostInput;
  disabled: boolean;
  resetToken?: number;
  onTestingChange?: (active: boolean) => void;
  cancelTestRef?: MutableRefObject<(() => Promise<void>) | null>;
}): HostConnectionTestController {
  const connectionTests = useCoreDataStore((s) => s.snapshot?.connection_tests);
  const input = buildHostInput();
  // Connection parameters and draft credentials define the in-memory test identity.
  const configuration = JSON.stringify([
    resetToken,
    input.id,
    input.address,
    input.port,
    input.user,
    input.password,
    input.private_key,
    input.clear_private_key,
    input.replace_private_key,
    input.ssh,
    input.proxy,
    input.remove_proxy,
  ]);
  const [testId, setTestId] = useState("");
  const [testedConfiguration, setTestedConfiguration] = useState("");
  const [localTest, setLocalTest] = useState<TestConnectionResult | null>(null);
  const [pending, setPending] = useState<TestAction | null>(null);
  const busy = pending !== null;
  const [error, setError] = useMessageState();
  const [notice, setNotice] = useMessageState();
  const [secretInput, setSecretInput] = useState("");
  const [mfaAnswers, setMfaAnswers] = useState<string[]>([]);
  const activeTestIdRef = useRef("");
  const generationRef = useRef(0);
  const busyRef = useRef(false);
  const startedRef = useRef(false);
  const prevResetTokenRef = useRef(resetToken);

  const snapshotTest = useMemo(() => {
    if (!testId) return null;
    return connectionTests?.find((t) => t.id === testId) ?? null;
  }, [connectionTests, testId]);

  const current = testedConfiguration === configuration ? snapshotTest ?? localTest : null;
  const isActive = Boolean(
    current &&
      !current.ok &&
      (current.state === "connecting" || current.state === "awaiting_user_action"),
  );

  const cancelObsoleteTest = async (id: string) => {
    try {
      await desktopCall("CancelHostConnectionTest", id);
    } catch (err) {
      useFeedbackStore.getState().setError(
        message("取消旧连接测试失败：{error}", "Failed to cancel previous connection test: {error}", {
          error: backendMessage(errorText(err)),
        }),
      );
    }
  };

  useEffect(() => {
    const tokenChanged = prevResetTokenRef.current !== resetToken;
    prevResetTokenRef.current = resetToken;
    if (tokenChanged) startedRef.current = false;
    generationRef.current++;
    busyRef.current = false;
    setTestId("");
    setTestedConfiguration("");
    setLocalTest(null);
    setPending(null);
    setError("");
    setSecretInput("");
    setNotice(
      startedRef.current
        ? message("连接参数已变化，请重新测试。", "Connection settings changed. Please test again.")
        : "",
    );
    return () => {
      // Invalidates pending start/continue/poll responses before cancelling a
      // known ID. A start RPC that returns later cancels its own returned ID.
      generationRef.current++;
      const id = activeTestIdRef.current;
      activeTestIdRef.current = "";
      if (id) void cancelObsoleteTest(id);
    };
  }, [configuration]);

  useEffect(() => {
    if (current) activeTestIdRef.current = isActive ? current.id : "";
    onTestingChange?.(isActive || busy);
  }, [isActive, busy, current, onTestingChange]);

  useEffect(() => {
    if (!testId || !current || current.state !== "connecting") return;
    let alive = true;
    const generation = generationRef.current;
    const timer = setInterval(() => {
      void desktopCall("ConnectionTest", testId)
        .then((next) => {
          if (alive && generation === generationRef.current) setLocalTest(adaptConnectionTest(next));
        })
        .catch((err) => {
          if (alive && generation === generationRef.current) {
            setError(errorText(err));
            clearInterval(timer);
          }
        });
    }, 550);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, [testId, current?.state]);

  useEffect(() => {
    const qLen = current?.challenge?.questions.length ?? 0;
    setMfaAnswers(Array.from({ length: qLen }, () => ""));
  }, [current?.challenge?.id]);

  const runTestAction = async (operation: () => Promise<import("../../api/desktopContract").protocol_TestConnectionResult>) => {
    if (busyRef.current) return;
    const generation = ++generationRef.current;
    busyRef.current = true;
    setPending("run");
    setError("");
    try {
      const next = await operation();
      if (generation !== generationRef.current) {
        await cancelObsoleteTest(next.id);
        return;
      }
      activeTestIdRef.current =
        !next.ok && (next.state === "connecting" || next.state === "awaiting_user_action")
          ? next.id
          : "";
      setTestId(next.id);
      setLocalTest(adaptConnectionTest(next));
      setSecretInput("");
    } catch (err) {
      if (generation === generationRef.current) setError(errorText(err));
    } finally {
      if (generation === generationRef.current) {
        busyRef.current = false;
        setPending(null);
      }
    }
  };

  useEffect(() => {
    if (!cancelTestRef) return;
    cancelTestRef.current = async () => {
      generationRef.current++;
      const id = activeTestIdRef.current;
      activeTestIdRef.current = "";
      busyRef.current = false;
      setPending(null);
      setTestId("");
      setLocalTest(null);
      if (id) {
        try {
          await desktopCall("CancelHostConnectionTest", id);
        } catch {
          // Best-effort cleanup before saving host configuration.
        }
      }
    };
    return () => {
      cancelTestRef.current = null;
    };
  }, [cancelTestRef]);

  const startTest = async () => {
    if (busyRef.current || disabled || isActive) return;
    const ssh = input.ssh;
    if (ssh?.auth_method === "agent" && !ssh.agent_fingerprint?.trim()) {
      setError(
        message(
          "请读取并选择用于此主机的 Agent 公钥，或填写公钥指纹。",
          "Load and select an SSH Agent public key for this host, or enter its fingerprint.",
        ),
      );
      return;
    }
    startedRef.current = true;
    setNotice("");
    setSecretInput("");
    setTestId("");
    setLocalTest(null);
    setTestedConfiguration(configuration);
    await runTestAction(() => desktopCall("TestHostConnection", input));
  };

  const cancelTest = async (source: "cancel" | "cancel-tray" = "cancel") => {
    if (!current || busyRef.current) return;
    const generation = ++generationRef.current;
    busyRef.current = true;
    setPending(source);
    setError("");
    try {
      await desktopCall("CancelHostConnectionTest", current.id);
      if (generation !== generationRef.current) return;
      activeTestIdRef.current = "";
      setTestId("");
      setLocalTest({
        ...current,
        ok: false,
        state: "closed",
        message: "已取消连接测试",
      });
      setSecretInput("");
    } catch (err) {
      if (generation === generationRef.current) setError(errorText(err));
    } finally {
      if (generation === generationRef.current) {
        busyRef.current = false;
        setPending(null);
      }
    }
  };

  const acceptTrust = async () => {
    const fingerprint = current?.fingerprint;
    if (!fingerprint) return;
    await runTestAction(() =>
      desktopCall(
        "ContinueHostConnectionTest",
        current.id,
        current.host_id || "",
        "",
        fingerprint,
      ),
    );
  };

  const submitSecret = async () => {
    if (!current) return;
    const detailHost =
      typeof current.error?.details?.host_id === "string"
        ? current.error.details.host_id
        : current.host_id || "";
    await runTestAction(() =>
      desktopCall(
        "ContinueHostConnectionTest",
        current.id,
        detailHost,
        secretInput,
        "",
      ),
    );
  };

  const submitMfa = async () => {
    if (!current?.challenge) return;
    const challenge = current.challenge;
    await runTestAction(async () => {
      await desktopCall("AnswerAuthentication", current.id, challenge.id, mfaAnswers);
      return desktopCall("ConnectionTest", current.id);
    });
  };

  const dismissResult = () => {
    if (isActive || busy) return;
    setTestId("");
    setTestedConfiguration("");
    setLocalTest(null);
    setNotice("");
    setError("");
  };

  const hasTrayContent = Boolean(notice || current || error);

  return {
    pending,
    busy,
    isActive,
    current,
    notice,
    error,
    secretInput,
    setSecretInput,
    mfaAnswers,
    setMfaAnswers,
    hasTrayContent,
    startTest,
    cancelTest,
    acceptTrust,
    submitSecret,
    submitMfa,
    dismissResult,
  };
}

export function HostConnectionTestButton({
  test,
  disabled,
}: {
  test: HostConnectionTestController;
  disabled: boolean;
}) {
  const { t } = useI18n();
  if (test.isActive) {
    return (
      <Button
        loading={test.pending === "cancel"} disabled={test.busy}
        onClick={() => void test.cancelTest()}
      >
        {t("取消测试", "Cancel test")}
      </Button>
    );
  }
  return (
    <Button
      disabled={disabled || test.busy}
      loading={test.pending === "run"}
      title={t(
        "检查目标可达性与登录认证，不影响已有连接和配置",
        "Verify host reachability and authentication without affecting existing connections or saved settings",
      )}
      onClick={() => void test.startTest()}
    >
      <Icon name="activity" className="sm" />
      <span>
        {test.pending === "run"
          ? t("启动中…", "Starting…")
          : test.current
            ? t("重新测试", "Retest")
            : t("测试连接", "Test connection")}
      </span>
    </Button>
  );
}

export function HostConnectionTestTray({
  test,
  hosts,
}: {
  test: HostConnectionTestController;
  hosts: Host[];
}) {
  const { t, locale } = useI18n();
  const continuing = test.pending === "run";
  const { current, busy, notice, error, secretInput, setSecretInput, mfaAnswers, setMfaAnswers } =
    test;

  if (!test.hasTrayContent) return null;

  const authDetailHostId =
    typeof current?.error?.details?.host_id === "string"
      ? current.error.details.host_id
      : current?.host_id ?? "";
  const authHost = hosts.find((h) => h.id === authDetailHostId);
  const authReason =
    typeof current?.error?.details?.reason === "string"
      ? current.error.details.reason
      : "";
  const trustHost = hosts.find((h) => h.id === current?.host_id);

  return (
    <div className="host-test-tray" data-ignore-dirty="true" aria-label={t("连接测试", "Connection test")}>
      {notice && (
        <div className="host-test-notice-row">
          <p className="footnote" role="status">
            {notice}
          </p>
          <ButtonBase
            className="host-test-dismiss"
            aria-label={t("关闭提示", "Dismiss notice")}
            onClick={test.dismissResult}
          >
            <Icon name="close" className="sm" />
          </ButtonBase>
        </div>
      )}

      {current && current.state === "connecting" && (
        <div className="msg-notice" role="status">
          {t("正在连接并握手验证…", "Connecting and verifying handshake…")}
        </div>
      )}

      {current && current.ok && (
        <div className="host-test-success-bar" role="status">
          <div style={{ minWidth: 0 }}>
            <div>{t("连接测试成功，目标可达且认证通过", "Connection test succeeded—host reachable and authenticated")}</div>
            {current.fingerprint ? (
              <div
                className="mono"
                style={{ fontSize: "var(--text-small)", marginTop: "var(--space-3)", overflowWrap: "anywhere" }}
              >
                {current.key_type
                  ? t("指纹 ({keyType})：{fingerprint}", "Fingerprint ({keyType}): {fingerprint}", {
                      keyType: current.key_type,
                      fingerprint: current.fingerprint,
                    })
                  : t("指纹：{fingerprint}", "Fingerprint: {fingerprint}", {
                      fingerprint: current.fingerprint,
                    })}
              </div>
            ) : null}
          </div>
          <ButtonBase
            className="host-test-dismiss"
            aria-label={t("关闭测试结果", "Dismiss test result")}
            onClick={test.dismissResult}
          >
            <Icon name="close" className="sm" />
          </ButtonBase>
        </div>
      )}

      {current && current.state === "awaiting_user_action" && current.stage === "trust" && (
        <div className="msg-warn" role="alert">
          <div style={{ fontWeight: "var(--weight-strong)", marginBottom: "var(--space-4)" }}>
            {current.changed
              ? t("测试收到变化后的主机密钥", "Test received a changed host key")
              : t("测试收到首次主机指纹", "Test received a new host fingerprint")}
            {trustHost ? ` · ${trustHost.name}` : ""}
          </div>
          <div
            className="mono"
            style={{ fontSize: "var(--text-small)", marginBottom: "var(--space-6)", overflowWrap: "anywhere" }}
          >
            {current.key_type ? `${current.key_type} · ` : ""}
            {current.fingerprint}
          </div>
          <p className="footnote" style={{ marginBottom: "var(--space-8)" }}>
            {t(
              "此次指纹确认仅用于本次测试；保存主机后首次正式连接时仍会核对一次并记住。",
              "This fingerprint confirmation applies only to this test. You will still verify and pin it on the first real connection after saving.",
            )}
          </p>
          <Toolbar layout="inline">
            <Button
              variant="primary" size="sm"
              loading={continuing} disabled={busy}
              onClick={() => void test.acceptTrust()}
            >
              {continuing
                ? t("继续中…", "Continuing…")
                : t("确认指纹并继续测试", "Trust & continue test")}
            </Button>
            <Button
              size="sm"
              loading={test.pending === "cancel-tray"} disabled={busy}
              onClick={() => void test.cancelTest("cancel-tray")}
            >
              {t("取消", "Cancel")}
            </Button>
          </Toolbar>
        </div>
      )}

      {current &&
        current.state === "awaiting_user_action" &&
        current.stage === "authentication" &&
        current.challenge && (
          <div className="msg-notice" role="status">
            <div style={{ fontWeight: "var(--weight-strong)", marginBottom: "var(--space-4)" }}>
              {t("交互式 MFA 验证（测试）", "Interactive MFA verification (test)")}
            </div>
            {current.challenge.instruction && (
              <p
                className="footnote"
                style={{ marginBottom: "var(--space-6)", whiteSpace: "pre-wrap" }}
              >
                {current.challenge.instruction}
              </p>
            )}
            {current.challenge.questions.map((q, idx) => (
              <FormField key={idx} style={{ marginBottom: "var(--space-6)" }}>
                <label>{q || t("验证项 {index}", "Prompt {index}", { index: idx + 1 })}</label>
                <Input
                  type={current.challenge?.echo[idx] ? "text" : "password"}
                  value={mfaAnswers[idx] ?? ""}
                  onChange={(e) => {
                    const next = [...mfaAnswers];
                    next[idx] = e.target.value;
                    setMfaAnswers(next);
                  }}
                />
              </FormField>
            ))}
            <Toolbar layout="inline">
              <Button
                variant="primary" size="sm"
                loading={continuing} disabled={busy}
                onClick={() => void test.submitMfa()}
              >
                {continuing ? t("提交中…", "Submitting…") : t("提交验证", "Submit")}
              </Button>
              <Button
                size="sm"
                loading={test.pending === "cancel-tray"} disabled={busy}
                onClick={() => void test.cancelTest("cancel-tray")}
              >
                {t("取消", "Cancel")}
              </Button>
            </Toolbar>
          </div>
        )}

      {current &&
        current.state === "awaiting_user_action" &&
        current.stage !== "trust" &&
        !current.challenge && (
          <div
            className={authReason === "missing" ? "msg-notice" : "msg-warn"}
            role="alert"
          >
            <div style={{ fontWeight: "var(--weight-strong)", marginBottom: "var(--space-4)" }}>
              {authReason === "missing_key"
                ? t("缺少已保存的私钥", "Saved private key missing")
                : authReason === "credential_store_error"
                  ? t("暂时无法读取本地保存的凭据", "Unable to read locally saved credentials")
                  : authReason === "rejected"
                    ? t("服务器拒绝了当前凭据", "Server rejected the provided credentials")
                    : t("需要提供测试凭据", "Credentials required for test")}
              {authHost ? ` · ${authHost.name}` : ""}
            </div>
            <p className="footnote" style={{ marginBottom: "var(--space-6)" }}>
              {translateBackendText(current.message || current.error?.message || "", locale) ||
                t(
                  "请输入密码或私钥口令继续测试（仅用于本次测试，不落盘）。",
                  "Enter password or key passphrase to continue (used only for this test, not saved).",
                )}
            </p>
            {authReason !== "missing_key" && (
              <div className="input-with-btn">
                <Input
                  type="password"
                  aria-label={t("测试密码或私钥解密口令", "Test password or key passphrase")}
                  value={secretInput}
                  placeholder={t("输入测试密码或私钥解密口令", "Enter test password or key passphrase")}
                  onChange={(e) => setSecretInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      void test.submitSecret();
                    }
                  }}
                />
                <Button
                  variant="primary" size="sm"
                  loading={continuing} disabled={busy}
                  onClick={() => void test.submitSecret()}
                >
                  {continuing ? t("验证中…", "Verifying…") : t("继续测试", "Continue test")}
                </Button>
              </div>
            )}
          </div>
        )}

      {current && !current.ok && current.state === "closed" && (
        <div className="msg-notice" role="status">
          <div className="host-test-notice-row">
            <span>
              {translateBackendText(current.message || "", locale) ||
                t("已取消连接测试", "Connection test cancelled")}
            </span>
            <ButtonBase
              className="host-test-dismiss"
              aria-label={t("关闭提示", "Dismiss notice")}
              onClick={test.dismissResult}
            >
              <Icon name="close" className="sm" />
            </ButtonBase>
          </div>
        </div>
      )}

      {current && !current.ok && current.state === "failed" && (
        <div className="msg-error" role="alert">
          <div className="host-test-notice-row">
            <span>
              {translateBackendText(current.message || current.error?.message || "", locale) ||
                t("连接测试未通过", "Connection test failed")}
            </span>
            <ButtonBase
              className="host-test-dismiss"
              aria-label={t("关闭错误", "Dismiss error")}
              onClick={test.dismissResult}
            >
              <Icon name="close" className="sm" />
            </ButtonBase>
          </div>
        </div>
      )}

      {error && (
        <div className="msg-error" role="alert">
          <div className="host-test-notice-row">
            <span>{translateBackendText(error, locale)}</span>
            <ButtonBase
              className="host-test-dismiss"
              aria-label={t("关闭错误", "Dismiss error")}
              onClick={test.dismissResult}
            >
              <Icon name="close" className="sm" />
            </ButtonBase>
          </div>
        </div>
      )}
    </div>
  );
}
