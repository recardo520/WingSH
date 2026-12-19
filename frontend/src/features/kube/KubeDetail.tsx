import { useState } from "react";
import { desktopCall, errorText } from "../../api";
import type {
  protocol_KubeBinding as Binding,
  protocol_KubeResource as Resource,
  protocol_KubeResult as Result,
  protocol_KubeScale as Receipt,
} from "../../api/desktopContract";
import { useCoreDataStore } from "../../app/state/coreStore";
import { Icon } from "../../shared/ui/Icon";
import { useI18n } from "../../shared/i18n";
import { KubeScale, ScaleStatus } from "./KubeScale";
import { KubeSessions, type Target } from "./KubeSessions";
import { KubeConnection } from "./KubeConnection";

const kinds = { pods: "Pod", deployments: "Deployment", statefulsets: "StatefulSet", services: "Service" };
type Kind = keyof typeof kinds;

function ResourceRow({
  item,
  binding,
  namespace,
  kind,
  inspect,
  scale,
}: {
  item: Resource;
  binding: Binding;
  namespace: string;
  kind: Kind;
  inspect: (target: Target) => void;
  scale?: () => void;
}) {
  const { t } = useI18n();
  const [choice, choose] = useState("");
  const containers = item.containers ?? [];
  const container = containers.includes(choice) ? choice : containers[0];
  const status =
    kind === "services" || item.state === "ScaledDown"
      ? "neutral"
      : ["Failed", "Error"].includes(item.state)
        ? "failed"
        : item.state === "Succeeded" ||
            (["Ready", "Running"].includes(item.state) && item.ready >= item.desired)
          ? "healthy"
          : "waiting";
  const open = (resource: Target["resource"]) => inspect({ namespace, pod: item.name, container, resource });
  return (
    <tr>
      <td>
        <strong>{item.name}</strong>
      </td>
      <td>
        <span className={"kube-state " + status}>{item.state}</span>
      </td>
      {kind !== "services" && (
        <td className="num">
          {item.ready}/{item.desired}
        </td>
      )}
      {kind === "pods" && (
        <td>
          {containers.length > 1 ? (
            <select
              className="native-input"
              aria-label={t("{name} 的容器", "Container for {name}", { name: item.name })}
              value={container}
              title={container}
              onChange={(e) => choose(e.target.value)}
            >
              {containers.map((c) => (
                <option key={c}>{c}</option>
              ))}
            </select>
          ) : (
            container || "—"
          )}
        </td>
      )}
      {(kind === "pods" || (kind === "deployments" && binding.scale_enabled)) && (
        <td>
          <div className="kube-actions">
            {kind === "deployments" && item.revision && scale && (
              <button className="btn sm" onClick={scale}>
                {t("扩缩容", "Scale")}
              </button>
            )}
            {kind === "pods" && container && (
              <>
                <button className="btn plain sm" onClick={() => open("logs")}>
                  {t("日志", "Logs")}
                </button>
                {item.state === "Running" && (
                  <>
                    <button className="btn plain sm" onClick={() => open("follow")}>
                      {t("实时日志", "Live logs")}
                    </button>
                    {binding.terminal_enabled && (
                      <button className="btn sm" onClick={() => open("terminal")}>
                        {t("终端", "Terminal")}
                      </button>
                    )}
                  </>
                )}
              </>
            )}
          </div>
        </td>
      )}
    </tr>
  );
}

export function KubeDetail({ binding: b, active }: { binding: Binding; active: boolean }) {
  const project = useCoreDataStore((s) => s.snapshot?.workspaces.find((w) => w.id === b.workspace_id)?.name);
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const [ns, setNS] = useState(b.namespaces?.[0] ?? "");
  const [kind, setKind] = useState<Kind>("pods");
  const [data, setData] = useState<Result>();
  const [pages, setPages] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [search, setSearch] = useState("");
  const [target, setTarget] = useState<Target>();
  const [scaling, setScaling] = useState<Resource>();
  const [receipt, setReceipt] = useState<Receipt>();
  const policy = (p: string) =>
    p === "confirm"
      ? t("逐次审批", "Ask each time")
      : p === "auto"
        ? t("自动允许", "Automatic")
        : t("禁止", "Denied");
  function reset() {
    setData(undefined);
    setSearch("");
    setError("");
    setPages([]);
    setReceipt(undefined);
  }
  async function read(tokens: string[] = []) {
    setBusy(true);
    setError("");
    setData(undefined);
    try {
      const result = await desktopCall("ReadKube", {
        workspace_id: b.workspace_id,
        cluster_id: b.id,
        namespace: ns,
        resource: kind,
        page_token: tokens.at(-1),
      });
      setPages(tokens);
      setData(result);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  const query = search.trim().toLowerCase();
  const rows =
    data?.items?.filter((item) =>
      [item.name, ...(item.containers ?? [])].some((v) => v.toLowerCase().includes(query)),
    ) ?? [];
  return (
    <section className="kube-detail" hidden={!active} aria-label={t("集群详情", "Cluster details")}>
      <header className="kube-heading">
        <Icon name="cluster" />
        <div>
          <span className="footnote">{project} / Kubernetes</span>
          <h2 title={b.context + " · " + b.id}>{b.context}</h2>
        </div>
        {expanded && (
          <button className="btn sm" onClick={() => setExpanded(false)}>
            <Icon name="arrowLeft" className="sm" />
            {t("返回资源列表", "Back to resources")}
          </button>
        )}
        <KubeConnection binding={b} />
      </header>
      <div className="kube-resources" hidden={expanded}>
        <div className="footnote kube-policy">
          <span>
            {t("AI 资源查询", "AI resources")} · {policy(b.read_policy)}
          </span>
          <span>
            {t("AI 日志", "AI logs")} · {policy(b.log_policy)}
          </span>
          <span>
            {t("扩缩容", "Scaling")} · {b.scale_enabled ? t("逐次审批", "Review") : t("关闭", "Off")}
          </span>
          <span>
            {t("终端", "Terminal")} · {b.terminal_enabled ? t("逐次审批", "Review") : t("关闭", "Off")}
          </span>
        </div>
        <div className="kube-toolbar">
          <label>
            {t("命名空间", "Namespace")}
            <select
              className="native-input"
              disabled={busy}
              value={ns}
              onChange={(e) => {
                reset();
                setNS(e.target.value);
              }}
            >
              {b.namespaces?.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </select>
          </label>
          <label>
            {t("资源", "Resource")}
            <select
              className="native-input"
              disabled={busy}
              value={kind}
              onChange={(e) => {
                reset();
                setKind(e.target.value as Kind);
              }}
            >
              {Object.entries(kinds).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          </label>
          <button
            className="btn primary"
            disabled={busy || !ns}
            onClick={() => {
              setReceipt(undefined);
              void read();
            }}
          >
            <Icon name="refresh" className="sm" />
            {busy ? t("查询中…", "Reading…") : data ? t("刷新", "Refresh") : t("查询", "Read")}
          </button>
          {data && (
            <input
              className="native-input"
              type="search"
              aria-label={t("筛选本页资源", "Filter this page")}
              placeholder={t("筛选本页资源…", "Filter this page…")}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          )}
        </div>
        {receipt && (
          <div className="kube-receipt" role="status">
            <strong>
              {t("上次操作", "Last operation")} · {receipt.deployment}
            </strong>{" "}
            · <ScaleStatus state={receipt.state} receipt={receipt} />
            <code>
              {t("回执", "Receipt")} {receipt.id}
            </code>
          </div>
        )}
        {error && (
          <p role="alert" className="msg-error">
            {error}
          </p>
        )}
        {!data && !error && !busy && (
          <p className="kube-empty">
            {t(
              "选择命名空间和资源类型，点击查询加载列表。",
              "Choose a namespace and resource, then select Read to load the list.",
            )}
          </p>
        )}
        {data && (
          <>
            {rows.length > 0 ? (
              <div className="kube-results">
                <table>
                  <thead>
                    <tr>
                      <th>{kinds[kind]}</th>
                      <th>{kind === "services" ? t("类型", "Type") : t("状态", "Status")}</th>
                      {kind !== "services" && <th>{t("就绪", "Ready")}</th>}
                      {kind === "pods" && <th>{t("容器", "Container")}</th>}
                      {(kind === "pods" || (kind === "deployments" && b.scale_enabled)) && (
                        <th className="kube-end">{t("操作", "Actions")}</th>
                      )}
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((item) => (
                      <ResourceRow
                        key={item.name}
                        item={item}
                        binding={b}
                        namespace={ns}
                        kind={kind}
                        inspect={setTarget}
                        scale={
                          receipt?.deployment === item.name && ["unknown", "pending"].includes(receipt.state)
                            ? undefined
                            : () => setScaling(item)
                        }
                      />
                    ))}
                  </tbody>
                </table>
              </div>
            ) : (
              <p className="kube-empty">
                {query
                  ? t("本页没有匹配的资源", "No matches on this page")
                  : data.truncated || pages.length
                    ? t("本页无资源", "No resources on this page")
                    : t("无资源", "No resources")}
              </p>
            )}
            {(pages.length > 0 || data.truncated) && (
              <div className="kube-row">
                <button
                  className="btn sm"
                  disabled={!pages.length || busy}
                  onClick={() => void read(pages.slice(0, -1))}
                >
                  {t("上一页", "Previous page")}
                </button>
                <span className="footnote">
                  {t("第 {n} 页", "Page {n}", { n: pages.length + 1 })} · {rows.length} /{" "}
                  {data.items?.length ?? 0}
                </span>
                <button
                  className="btn sm"
                  disabled={!data.next_page_token || busy}
                  onClick={() => data.next_page_token && void read([...pages, data.next_page_token])}
                >
                  {t("下一页", "Next page")}
                </button>
                {data.truncated && !data.next_page_token && (
                  <span className="footnote">
                    {t("结果不完整，未收到下一页游标。", "Partial results. No next page token received.")}
                  </span>
                )}
              </div>
            )}
          </>
        )}
      </div>
      {scaling && active && (
        <KubeScale
          item={scaling}
          binding={b}
          namespace={ns}
          close={() => setScaling(undefined)}
          complete={(result) => {
            setScaling(undefined);
            setReceipt(result);
            if (result.state === "written" || result.state === "conflict") void read();
          }}
        />
      )}
      <KubeSessions
        active={active}
        binding={b}
        target={target}
        clear={() => setTarget(undefined)}
        expanded={expanded}
        setExpanded={setExpanded}
      />
    </section>
  );
}
