import { Modal } from "../../shared/ui/Modal";
import { useEffect, useRef, useState } from "react";
import { desktopCall, errorText } from "../../api";
import type {
  protocol_KubeBinding as Binding,
  protocol_KubeStream as Stream,
} from "../../api/desktopContract";
import { PodTerminal } from "./PodTerminal";
import { useI18n } from "../../shared/i18n";

export type Target = {
  pod: string;
  container: string;
  resource: "follow" | "terminal" | "logs";
  namespace: string;
};

export function KubeSessions({
  binding: b,
  target,
  clear,
  expanded,
  setExpanded,
  active,
}: {
  active: boolean;
  expanded: boolean;
  setExpanded: (value: boolean) => void;
  binding: Binding;
  target?: Target;
  clear: () => void;
}) {
  const { t } = useI18n();
  const [streams, setStreams] = useState<Stream[]>([]);
  const [selected, setSelected] = useState<Stream>();
  const [opening, setOpening] = useState(false);
  const [openError, setOpenError] = useState("");
  const [error, setError] = useState("");
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    if (!active) return;
    let disposed = false;
    let timer: number;
    async function list() {
      try {
        const rows = await desktopCall("KubeStreams", b.workspace_id, b.id);
        if (disposed) return;
        setError("");
        setStreams(rows ?? []);
        timer = window.setTimeout(list, 2000);
      } catch (e) {
        if (!disposed) setError(errorText(e));
      }
    }
    void list();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [active, b.id, b.workspace_id, refresh]);
  async function start() {
    if (!target) return;
    setOpening(true);
    setOpenError("");
    try {
      const opened = await desktopCall("OpenKubeStream", {
        workspace_id: b.workspace_id,
        cluster_id: b.id,
        ...target,
      });
      setSelected(opened);
      setExpanded(true);
      setRefresh((n) => n + 1);
      clear();
    } catch (e) {
      setOpenError(errorText(e));
    } finally {
      setOpening(false);
    }
  }
  function close() {
    setSelected(undefined);
    setExpanded(false);
    setRefresh((n) => n + 1);
  }
  function dismiss() {
    setOpenError("");
    clear();
  }
  const others = streams.filter((v) => v.id !== selected?.id);
  return (
    <>
      {active &&
        target &&
        (target.resource === "logs" ? (
          <LogSample binding={b} target={target} close={dismiss} />
        ) : (
          <Modal
            title={
              target.resource === "terminal"
                ? t("打开 Pod 终端", "Open Pod terminal")
                : t("跟踪实时日志", "Follow live logs")
            }
            close={dismiss}
            busy={opening}
          >
            <div className="dialog-body kube-stack">
              <dl className="kube-facts">
                <dt>Context</dt>
                <dd>{b.context}</dd>
                <dt>{t("命名空间", "Namespace")}</dt>
                <dd>{target.namespace}</dd>
                <dt>Pod</dt>
                <dd>{target.pod}</dd>
                <dt>{t("容器", "Container")}</dt>
                <dd>{target.container}</dd>
              </dl>
              <p className={target.resource === "terminal" ? "kube-warning" : "footnote"}>
                {target.resource === "terminal"
                  ? t(
                      "在此容器中打开 /bin/sh，可执行命令并访问挂载凭据。",
                      "Open /bin/sh inside this container. Commands can access mounted credentials.",
                    )
                  : t(
                      "读取最近一小时最多 100 行并继续跟踪。",
                      "Read up to 100 lines from the last hour and follow new logs.",
                    )}
              </p>
              {openError && (
                <p role="alert" className="msg-error">
                  {openError}
                </p>
              )}
            </div>
            <div className="dialog-foot">
              <button className="btn" disabled={opening} onClick={dismiss}>
                {t("取消", "Cancel")}
              </button>
              <button className="btn primary" disabled={opening} onClick={() => void start()}>
                {t("确认连接", "Connect now")}
              </button>
            </div>
          </Modal>
        ))}
      {error && (
        <p role="alert" className="msg-error">
          {error}
        </p>
      )}
      {(others.length > 0 || (selected && !expanded)) && (
        <div className="kube-row kube-switch">
          {selected && !expanded && (
            <button className="btn sm" onClick={() => setExpanded(true)}>
              {t("查看当前会话", "Show current session")}
            </button>
          )}
          {others.map((v) => (
            <button
              key={v.id}
              className="btn sm"
              onClick={() => {
                setSelected(v);
                setExpanded(true);
                dismiss();
              }}
            >
              {v.caller} ·{" "}
              {v.query.resource === "terminal" ? t("终端", "Terminal") : t("实时日志", "Live logs")} ·{" "}
              {v.query.namespace}/{v.query.pod}/{v.query.container} · {v.id.slice(-5)}
            </button>
          ))}
        </div>
      )}
      {active &&
        expanded &&
        selected &&
        (selected.query.resource === "terminal" ? (
          <PodTerminal key={selected.id} initial={selected} close={close} />
        ) : (
          <Session key={selected.id} initial={selected} close={close} />
        ))}
    </>
  );
}

function LogSample({ binding, target, close }: { binding: Binding; target: Target; close: () => void }) {
  const { t } = useI18n();
  const [sample, setSample] = useState<{ text?: string; truncated: boolean }>();
  const [error, setError] = useState("");
  useEffect(() => {
    let disposed = false;
    desktopCall("ReadKube", { workspace_id: binding.workspace_id, cluster_id: binding.id, ...target })
      .then((result) => {
        if (!disposed) setSample(result);
      })
      .catch((e) => {
        if (!disposed) setError(errorText(e));
      });
    return () => {
      disposed = true;
    };
  }, [binding.workspace_id, binding.id, target]);
  return (
    <Modal title={t("容器日志", "Container logs")} close={close} size="lg">
      <div className="dialog-body kube-stack">
        <strong>
          {binding.context} / {target.namespace} / {target.pod} / {target.container}
        </strong>
        {error ? (
          <p role="alert" className="msg-error">
            {error}
          </p>
        ) : (
          <pre className="kube-log" tabIndex={0}>
            {sample ? sample.text || t("无日志", "No logs") : t("读取中…", "Reading…")}
          </pre>
        )}
        {sample?.truncated && (
          <span className="footnote">
            {t("仅最近一小时，最多 200 行 / 64 KiB。", "Last hour only, up to 200 lines / 64 KiB.")}
          </span>
        )}
      </div>
    </Modal>
  );
}

function Session({ initial, close }: { initial: Stream; close: () => void }) {
  const { t } = useI18n();
  const [v, setView] = useState(initial);
  const [output, setOutput] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [gap, setGap] = useState(false);
  const follow = useRef(true);
  const scroll = useRef<HTMLPreElement>(null);
  const base = { workspace_id: initial.query.workspace_id, id: initial.id };
  useEffect(() => {
    let disposed = false;
    let timer: number;
    let after = 0;
    async function poll() {
      try {
        const page = await desktopCall("KubeStreamAction", {
          workspace_id: initial.query.workspace_id,
          id: initial.id,
          action: "read",
          after,
        });
        if (disposed) return;
        setView((old) => (old.sequence > page.sequence ? old : page));
        if (page.gap) setGap(true);
        setOutput((old) => (old + (page.text ?? "")).slice(-262144));
        after = page.next_after;
        if (page.state === "running") timer = window.setTimeout(poll, 600);
      } catch (e) {
        if (!disposed) {
          setError(errorText(e));
          setView((old) => ({ ...old, state: "unavailable" }));
        }
      }
    }
    void poll();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [initial.id, initial.query.workspace_id]);
  useEffect(() => {
    const el = scroll.current;
    if (el && follow.current) el.scrollTop = el.scrollHeight;
  }, [output]);
  async function stop() {
    setBusy(true);
    setError("");
    try {
      await desktopCall("KubeStreamAction", { ...base, action: "close" });
      close();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="kube-session">
      <strong>
        {v.caller} · {v.query.namespace}/{v.query.pod}/{v.query.container}
      </strong>
      <div className="footnote">
        {v.state === "running"
          ? t("跟踪中", "Following")
          : v.state === "unavailable"
            ? t("读取中断，会话状态未知", "Read interrupted. Session status unknown")
            : v.state}{" "}
        ·{" "}
        {t(
          "最长 10 分钟，最多 4 MiB。关闭标签不会结束会话。",
          "Up to 10 minutes or 4 MiB. Closing this tab leaves the session open.",
        )}
      </div>
      <pre
        className="kube-log"
        ref={scroll}
        tabIndex={0}
        onScroll={(e) => {
          const el = e.currentTarget;
          follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 8;
        }}
      >
        {output || t("暂无输出", "No output yet")}
      </pre>
      {gap && (
        <p className="msg-error">{t("输出缺失或连接中断。", "Output missing or connection interrupted.")}</p>
      )}
      {error && (
        <p role="alert" className="msg-error">
          {error}
        </p>
      )}
      <div className="kube-row">
        {v.state === "unavailable" && (
          <button className="btn" disabled={busy} onClick={close}>
            {t("关闭视图", "Dismiss")}
          </button>
        )}
        <button className="btn danger" disabled={busy} onClick={() => void stop()}>
          {t("结束会话", "End session")}
        </button>
      </div>
    </section>
  );
}
