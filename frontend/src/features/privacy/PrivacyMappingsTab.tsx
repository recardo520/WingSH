import { Toolbar } from "../../shared/patterns";
import { Button, ButtonBase, Input, LinkButton, Select } from "../../shared/ui/Controls";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  desktopCall,
  errorText,
  type Host,
  type PrivacyMappingEntry,
  type PrivacyMappingPage,
  type PrivacyMappingReveal,
} from "../../api";
import { useCoreActions, useFeedbackStore } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/tabsStore";
import { translateBackendText, useI18n, message, renderMessage, type DisplayMessage } from "../../shared/i18n";
import {
  PRIVACY_CATEGORIES,
  categoryMeta,
  channelLabel,
  engineLabel,
  formatCount,
  formatShortTime,
} from "./privacyLabels";

const PAGE_SIZE = 25;
const REVEAL_TTL_MS = 15_000;

type MappingGroup = {
  key: string;
  items: PrivacyMappingEntry[];
};

function groupMappingItems(items: PrivacyMappingEntry[]): MappingGroup[] {
  const groups: MappingGroup[] = [];
  const byKey = new Map<string, MappingGroup>();
  for (const item of items) {
    const context = item.context;
    // A row without committed output context cannot be safely associated with
    // another row, so keep it as its own entry.
    const key = context?.host_id && context.channel && context.source_id
      ? [context.host_id, context.channel, context.source_id, item.last_seen_at].join("\u0000")
      : `mapping:${item.alias}`;
    let group = byKey.get(key);
    if (!group) {
      group = { key, items: [] };
      byKey.set(key, group);
      groups.push(group);
    }
    group.items.push(item);
  }
  return groups;
}

export function PrivacyMappingsTab({
  visible,
  hosts,
  modelBackend,
  processId,
  statsGeneration,
  mappingEpoch,
  onOpenRules,
  activeEntities,
  eventSeq,
  modelUnavailable,
}: {
  visible: boolean;
  hosts: Host[];
  modelBackend?: string;
  processId: string;
  statsGeneration: number;
  mappingEpoch: number;
  onOpenRules?: () => void;
  activeEntities: number;
  eventSeq: number;
  modelUnavailable: boolean;
}) {
  const { t, locale, isEn } = useI18n();
  const { refresh } = useCoreActions();
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const copyText = useFeedbackStore((s) => s.copyText);
  const copiedKey = useFeedbackStore((s) => s.copiedKey);
  const mappingTarget = useNavigationStore((s) => s.mappingTarget);
  const [aliasFilter, setAliasFilter] = useState("");
  const [hostFilter, setHostFilter] = useState("");
  const [categoryFilter, setCategoryFilter] = useState("");
  const scope = JSON.stringify([aliasFilter, hostFilter, categoryFilter, processId, statsGeneration, mappingEpoch]);
  const [revision, setRevision] = useState(0);
  const cursor = useRef<{ scope: string; committed: number; target?: number }>({ scope, committed: 0 });
  const [result, setPage] = useState<{ scope: string; offset: number; data: PrivacyMappingPage } | null>(null);
  const page = result?.scope === scope ? result.data : null;
  const offset = result?.scope === scope ? result.offset : 0;
  const [pendingLoad, setPendingLoad] = useState<"background" | "refresh" | "previous" | "next" | null>(null);
  const loading = pendingLoad !== null;
  const [error, setError] = useState("");

  // Revealed original values live strictly in ephemeral component state,
  // auto-cleared after 15s, on filter/page change, on unmount, or on window blur.
  const [revealed, setRevealed] = useState<Record<string, PrivacyMappingReveal>>({});
  const [revealBusy, setRevealBusy] = useState<string>("");
  const [revealErrors, setRevealErrors] = useState<Record<string, DisplayMessage>>({});
  const [allowConfirmAlias, setAllowConfirmAlias] = useState("");
  const [allowScopeHostId, setAllowScopeHostId] = useState("");
  const [allowBusy, setAllowBusy] = useState(false);

  const reqSeqRef = useRef(0);
  const revealEpochRef = useRef(0);
  const acceptedRef = useRef({ processId: "", generation: 0, mappingEpoch: 0 });
  const revealTimersRef = useRef<Map<string, ReturnType<typeof setTimeout>>>(new Map());
  const clearAllReveals = useCallback(() => {
    revealEpochRef.current++;
    for (const t of revealTimersRef.current.values()) clearTimeout(t);
    revealTimersRef.current.clear();
    setRevealed({});
    setRevealErrors({});
    setRevealBusy("");
  }, []);

  useEffect(() => {
    reqSeqRef.current++;
    setPendingLoad(null);
    clearAllReveals();
    setPage(null);
    cursor.current = { scope: "", committed: 0 };
  }, [visible, processId, statsGeneration, mappingEpoch, clearAllReveals]);

  useEffect(() => {
    const onBlur = () => clearAllReveals();
    window.addEventListener("blur", onBlur);
    return () => {
      window.removeEventListener("blur", onBlur);
      clearAllReveals();
    };
  }, [clearAllReveals]);

  useEffect(() => {
    setAllowConfirmAlias("");
    setPendingLoad(null);
  }, [scope]);

  const onChangeHost = (next: string) => {
    setHostFilter(next);
    clearAllReveals();
  };
  const onChangeCategory = (next: string) => {
    setCategoryFilter(next);
    clearAllReveals();
  };

  useEffect(() => {
    if (!mappingTarget) return;
    setHostFilter(mappingTarget.hostId);
    setAliasFilter(mappingTarget.alias);
    setCategoryFilter("");
    clearAllReveals();
  }, [mappingTarget, clearAllReveals]);

  const load = useCallback(async (requestedOffset?: number) => {
    if (!visible) return;
    if (cursor.current.scope !== scope) cursor.current = { scope, committed: 0 };
    // Live updates follow an in-flight page change until the latest request settles.
    const position = cursor.current;
    const start = requestedOffset ?? position.target ?? position.committed;
    position.target = start;
    const seq = ++reqSeqRef.current;
    setPendingLoad(action => action ?? "background");
    setError("");
    try {
      const res = await desktopCall("PrivacyMappings", {
        alias: aliasFilter || undefined,
        host_id: hostFilter || undefined,
        category: categoryFilter || undefined,
        offset: start,
        limit: PAGE_SIZE,
      });
      if (seq !== reqSeqRef.current) return;
      if (res.process_id === processId && (res.mapping_epoch < mappingEpoch || res.stats_generation < statsGeneration)) return;
      const cur = acceptedRef.current;
      if (
        cur.processId === res.process_id &&
        (res.stats_generation < cur.generation || res.mapping_epoch < cur.mappingEpoch)
      ) {
        return;
      }
      if (cur.processId && (cur.processId !== res.process_id || cur.generation !== res.stats_generation || cur.mappingEpoch !== res.mapping_epoch)) {
        clearAllReveals();
      }
      acceptedRef.current = {
        processId: res.process_id,
        generation: res.stats_generation,
        mappingEpoch: res.mapping_epoch,
      };
      const items = (res.items ?? []).map((item) => ({
        ...item, hosts: item.hosts ?? [], host_ids: item.host_ids ?? undefined,
      }));
      position.committed = start;
      setPage({ scope, offset: start, data: { ...res, items } });
    } catch (e) {
      if (seq === reqSeqRef.current) setError(errorText(e));
    } finally {
      if (seq === reqSeqRef.current) {
        delete position.target;
        setPendingLoad(null);
      }
    }
  }, [visible, aliasFilter, hostFilter, categoryFilter, scope, processId, statsGeneration, mappingEpoch, clearAllReveals]);

  useEffect(() => {
    void load();
    return () => { reqSeqRef.current++; };
  }, [load, activeEntities, eventSeq, revision]);

  const hideAlias = (alias: string) => {
    const existing = revealTimersRef.current.get(alias);
    if (existing) {
      clearTimeout(existing);
      revealTimersRef.current.delete(alias);
    }
    setRevealed((prev) => {
      if (!(alias in prev)) return prev;
      const next = { ...prev };
      delete next[alias];
      return next;
    });
  };

  const revealAlias = async (alias: string) => {
    if (revealBusy) return;
    const epoch = ++revealEpochRef.current;
    setRevealBusy(alias);
    setRevealErrors((prev) => {
      if (!(alias in prev)) return prev;
      const next = { ...prev };
      delete next[alias];
      return next;
    });
    try {
      const res = await desktopCall("RevealPrivacyMapping", alias);
      if (epoch !== revealEpochRef.current) return;
      const cur = acceptedRef.current;
      if (
        cur.processId &&
        res.process_id &&
        (cur.processId !== res.process_id || cur.generation !== res.stats_generation || cur.mappingEpoch !== res.mapping_epoch)
      ) {
        setRevealErrors((prev) => ({
          ...prev,
          [alias]: message(
            "应用会话已更新，请刷新列表后重试",
            "App session updated. Refresh the list and try again.",
          ),
        }));
        return;
      }
      setRevealed((prev) => ({ ...prev, [alias]: res }));
      const prevTimer = revealTimersRef.current.get(alias);
      if (prevTimer) clearTimeout(prevTimer);
      const tid = setTimeout(() => {
        revealTimersRef.current.delete(alias);
        setRevealed((prev) => {
          if (!(alias in prev)) return prev;
          const next = { ...prev };
          delete next[alias];
          return next;
        });
      }, REVEAL_TTL_MS);
      revealTimersRef.current.set(alias, tid);
    } catch (e) {
      if (epoch === revealEpochRef.current) {
        setRevealErrors((prev) => ({ ...prev, [alias]: errorText(e) }));
      }
    } finally {
      if (epoch === revealEpochRef.current) setRevealBusy("");
    }
  };

  const addAllowFromAlias = async (alias: string, scopeHostId: string) => {
    if (allowBusy || !scopeHostId) return;
    setAllowBusy(true);
    setRevealErrors((prev) => {
      if (!(alias in prev)) return prev;
      const next = { ...prev };
      delete next[alias];
      return next;
    });
    try {
      await desktopCall("AddPrivacyAllowFromAlias", alias, scopeHostId);
      setAllowConfirmAlias("");
      await refresh();
      pushToast(
        message(
          "已将该误报加入指定主机的隐私例外",
          "Added this false positive to the host's allowlist",
        ),
      );
      setRevision(value => value + 1);
    } catch (e) {
      setRevealErrors((prev) => ({ ...prev, [alias]: errorText(e) }));
    } finally {
      setAllowBusy(false);
    }
  };

  const items = page?.items ?? [];
  const total = page?.total ?? 0;
  const groups = groupMappingItems(items);
  const renderContext = (item: PrivacyMappingEntry, grouped = false) => {
    const shown = revealed[item.alias];
    if (!item.context) {
      return (
        <div className="pv-no-ctx">
          <span>{t("暂无已保留的上下文", "No retained context")}</span>
          <span className="num">
            {t("最近命中 {time}", "Last seen {time}", {
              time: formatShortTime(item.last_seen_at),
            })}
          </span>
        </div>
      );
    }
    const sourceHost = hosts.find((host) => host.id === item.context?.host_id)?.name || item.context.host_id;
    const showSourceHost = Boolean(sourceHost) && !(item.hosts.length === 1 && item.hosts[0] === sourceHost);
    return (
      <div className={`pv-ctx-box${grouped ? " pv-ctx-box-grouped" : ""}`}>
        {!grouped && (
          <div className="pv-ctx-meta">
            <div className="pv-ctx-meta-left">
              {showSourceHost && (
                <>
                  <span>{sourceHost}</span>
                  <span className="pv-meta-sep" aria-hidden="true">·</span>
                </>
              )}
              <span>{channelLabel(item.context.channel)}</span>
              {item.context.channel === "job_output" && item.context.source_id && hosts.some((host) => host.id === item.context?.host_id) && <LinkButton onClick={() => openHostTasks(item.context!.host_id, item.context!.source_id)}>{t("查看来源任务", "View source job")}</LinkButton>}
            </div>
            <span className="num pv-ctx-time">{formatShortTime(item.last_seen_at)}</span>
          </div>
        )}
        <code
          className="mono pv-ctx-code"
          aria-label={t("已脱敏的命中上下文", "Redacted match context")}
        >
          {item.context.before}
          <mark className={shown ? "is-revealed" : ""}>
            {t("[此敏感值]", "[REDACTED]")}
          </mark>
          {item.context.after}
        </code>
      </div>
    );
  };

  return (
    <div className="pv-mappings-wrap" aria-busy={loading}>
      <Toolbar layout="split" className="pv-mappings-toolbar">
        <Toolbar className="pv-mappings-filters">
          <Input appearance="compact" aria-label={t("按完整代号查找", "Find exact alias")} placeholder={t("粘贴完整代号", "Paste full alias")} value={aliasFilter} onChange={(e) => {
            setAliasFilter(e.target.value.trim()); clearAllReveals();
          }} />

          <Select
            compact className="mapping-scope"
            aria-label={t("按主机筛选替换明细", "Filter alias mappings by host")}
            value={hostFilter}
            onChange={(e) => onChangeHost(e.target.value)}
          >
            <option value="">{t("全部主机", "All hosts")}</option>
            {hosts.map((h) => (
              <option key={h.id} value={h.id}>
                {h.name}
              </option>
            ))}
          </Select>
          <Select
            compact className="mapping-scope"
            aria-label={t(
              "按类别筛选替换明细",
              "Filter alias mappings by category",
            )}
            value={categoryFilter}
            onChange={(e) => onChangeCategory(e.target.value)}
          >
            <option value="">{t("全部类别", "All categories")}</option>
            {PRIVACY_CATEGORIES.map((c) => (
              <option key={c.key} value={c.key}>
                {c.label}
              </option>
            ))}
          </Select>
          <Button
            size="sm"
            loading={pendingLoad === "refresh"} disabled={loading}
            onClick={() => {
              setPendingLoad("refresh");
              void load();
            }}
          >
            {pendingLoad === "refresh" ? t("读取中…", "Loading…") : t("刷新", "Refresh")}
          </Button>
        </Toolbar>

        <span className="footnote">
          {t(
            "共 {total} 条替换明细 · 原值展开 15 秒后收起",
            "{total} alias mappings · Revealed values hide after 15s",
            {
              total: formatCount(total),
            },
          )}
          {onOpenRules && (
            <>
              {" · "}
              <LinkButton
                tone="subtle"
                onClick={onOpenRules}
              >
                {t("调整过期时长", "Adjust TTL")}
              </LinkButton>
            </>
          )}
        </span>
      </Toolbar>

      {error && (
        <div className="msg-error" role="alert">
          {translateBackendText(error, locale)}
        </div>
      )}

      {!loading && !error && items.length === 0 ? (
        <div className="pv-surface pv-mappings-empty">
          <p>
            {aliasFilter
              ? t("此代号在当前主机范围内不存在或已过期", "This alias is unavailable for the selected host or has expired")
              : hostFilter || categoryFilter
              ? t(
                  "当前筛选下暂无替换明细",
                  "No alias mappings match the current filters",
                )
              : modelUnavailable
                ? t(
                    "本地模型暂不可用，AI 输出读取受阻",
                    "Local model unavailable; AI output reading is blocked",
                  )
                : t(
                    "本次启动后暂无已交付给 AI 的替换明细",
                    "No alias mappings sent to AI in this session yet",
                  )}
          </p>
          <p className="footnote">
            {aliasFilter
              ? t("返回来源重新读取受保护内容，获取当前有效代号。", "Return to the source and reread protected content to obtain a current alias.")
              : hostFilter || categoryFilter
              ? t(
                  "可切换为全部主机、全部类别查看。",
                  "Switch to All hosts and All categories to view all mappings.",
                )
              : modelUnavailable
                ? t(
                    "请先在“规则与模型”检查模型状态，恢复后继续读取原任务输出。",
                    "Check the model status in Rules & model, then retry reading task output.",
                  )
                : t(
                    "AI 读取受保护内容后，这里会显示替换明细。",
                    "Alias mappings appear here after AI reads protected content.",
                  )}
          </p>
        </div>
      ) : (
        <div
          className="pv-surface pv-map-list"
          role="list"
          aria-label={t("本次会话替换明细", "Session alias mappings")}
        >
          {groups.map((group) => {
            const grouped = group.items.length > 1;
            const representative = group.items[0];
            const categories = [...new Set(group.items.map((item) => categoryMeta(item.category).label))];
            return (
              <article
                key={group.key}
                role="listitem"
                className={grouped ? "pv-map-group" : "pv-map-group-shell"}
              >
                {grouped && (
                  <div className="pv-map-group-head">
                    <span className="pv-output-label">{t("同一段文本输出", "Same text output")}</span>
                    <span className="pv-meta-sep" aria-hidden="true">·</span>
                    <span>{t("包含 {n} 个敏感值", "{n} sensitive values", { n: formatCount(group.items.length) })}</span>
                    <span className="pv-group-categories">{categories.join(isEn ? ", " : "、")}</span>
                    {representative.context && (
                      <span className="pv-group-source">
                        {channelLabel(representative.context.channel)}
                        {representative.context.channel === "job_output" && representative.context.source_id && hosts.some((host) => host.id === representative.context?.host_id) && <LinkButton onClick={() => openHostTasks(representative.context!.host_id, representative.context!.source_id)}>{t("查看来源任务", "View source job")}</LinkButton>}
                        <span className="num pv-ctx-time">{formatShortTime(representative.last_seen_at)}</span>
                      </span>
                    )}
                  </div>
                )}
                <div className={grouped ? "pv-map-group-items" : undefined}>
                  {group.items.map((item) => {
                    const observedHosts = hosts.filter((host) => item.host_ids?.includes(host.id));
                    const canAllow = !item.restricted && observedHosts.length > 0 &&
                      (item.category === "pii" || item.category === "network");
                    const cat = categoryMeta(item.category);
                    const shown = revealed[item.alias];
                    const revErr = revealErrors[item.alias] ? renderMessage(revealErrors[item.alias], locale) : "";
                    const isRevealing = revealBusy === item.alias;
                    const isCopied = copiedKey === `privacy-alias:${item.alias}`;
                    const hostSummary =
                      item.hosts.length > 0
                        ? `${item.hosts.join(isEn ? ", " : "、")}${item.hosts_truncated ? t(" 等", " …") : ""}`
                        : "—";

                    return (
                      <article
                        key={item.alias}
                        role={grouped ? "group" : undefined}
                        className={`pv-map-item${grouped ? " pv-map-item-nested" : ""}`}
                      >
                        <div className="pv-map-head">
                          <div className="pv-map-head-left">
                            <span className="pv-cat-pill">
                              <i className="pv-dot" style={{ background: cat.color }} />
                              {cat.label}
                            </span>
                            <ButtonBase
                              className="pv-alias-chip mono"
                              title={t(
                                "点击复制安全代号：{alias}",
                                "Click to copy alias: {alias}",
                                { alias: item.alias },
                              )}
                              onClick={() => void copyText(item.alias, message("已复制安全代号", "Copied alias"), `privacy-alias:${item.alias}`)}
                            >
                              <span className="pv-alias-text">{item.alias}</span>
                              <span className="pv-alias-copy">
                                {isCopied ? t("已复制", "Copied") : t("复制", "Copy")}
                              </span>
                            </ButtonBase>
                            <span
                              className={`pv-scope-tag ${item.restricted ? "restricted" : ""}`}
                            >
                              {item.restricted
                                ? t("仅来源主机", "Source host only")
                                : t("受保护主机共享", "Shared across protected hosts")}
                            </span>
                            <span className="pv-hosts-inline" title={hostSummary}>
                              {hostSummary}
                            </span>
                            <span className="pv-meta-sep" aria-hidden="true">·</span>
                            <span
                              className={`pv-engine-tag ${["model", "model_only", "rule+model"].includes(item.origin_engine) ? "model" : ""}`}
                            >
                              {engineLabel(item.origin_engine, modelBackend)}
                            </span>
                          </div>

                          <div className="pv-map-head-right">
                            <span className="pv-map-counts mono num">
                              <span>
                                {t("拦 {n}", "Redacted {n}", {
                                  n: formatCount(item.hit_count),
                                })}
                              </span>
                              <span className="pv-restore-inline">
                                {t("还 {n}", "Restored {n}", {
                                  n: formatCount(item.restore_count),
                                })}
                              </span>
                            </span>
                            {canAllow && (
                              <Button
                                size="sm"
                                disabled={allowBusy}
                                title={t(
                                  "仅支持对个人隐私（PII）与网络/主机类别的误报加入例外，不豁免凭据与自定义敏感词",
                                  "Only false positives in PII and Network/Host categories can be allowlisted; secrets and custom terms cannot be exempted.",
                                )}
                                onClick={() => {
                                  if (allowConfirmAlias === item.alias) {
                                    setAllowConfirmAlias("");
                                  } else {
                                    setAllowConfirmAlias(item.alias);
                                    setAllowScopeHostId(observedHosts.find((host) => host.id === item.context?.host_id)?.id ?? observedHosts[0].id);
                                  }
                                }}
                              >
                                {t("加入例外…", "Allowlist…")}
                              </Button>
                            )}
                            {shown ? (
                              <Button
                                size="sm" variant="warn" className="pv-reveal-toggle"
                                onClick={() => hideAlias(item.alias)}
                              >
                                {t("隐藏原值", "Hide original")}
                              </Button>
                            ) : (
                              <Button
                                size="sm" className="pv-reveal-toggle"
                                loading={isRevealing} disabled={Boolean(revealBusy)}
                                onClick={() => void revealAlias(item.alias)}
                              >
                                {isRevealing
                                  ? t("读取中…", "Loading…")
                                  : t("查看原值", "Reveal")}
                              </Button>
                            )}
                          </div>
                        </div>

                        {grouped ? renderContext(item, true) : renderContext(item)}

                        {shown && (
                          <div className="pv-reveal-strip">
                            <div className="pv-reveal-strip-left">
                              <span className="pv-reveal-label">
                                {t("敏感原值", "Original value")}
                              </span>
                              <code className="mono pv-reveal-val">{shown.value}</code>
                            </div>
                            <div className="pv-reveal-strip-right">
                              <span className="footnote num">
                                {t("{n} 字节", "{n} B", { n: shown.length })}
                                {shown.truncated ? t("（已截断）", " (truncated)") : ""}
                              </span>
                              <Button
                                size="sm"
                                onClick={() => hideAlias(item.alias)}
                              >
                                {t("隐藏", "Hide")}
                              </Button>
                            </div>
                          </div>
                        )}

                        {allowConfirmAlias === item.alias &&
                          canAllow && (
                            <div className="msg-notice" role="status" style={{ marginTop: "var(--space-8)", marginBottom: 0 }}>
                              <div style={{ marginBottom: "var(--space-6)" }}>
                                {isEn ? (
                                  <>
                                    Add the original value for{" "}
                                    <code className="mono">{item.alias}</code> to this
                                    category&apos;s exact allowlist (applies to PII and
                                    Network detection only):
                                  </>
                                ) : (
                                  <>
                                    将代号 <code className="mono">{item.alias}</code>{" "}
                                    对应的原值加入当前类别的精确白名单（仅对 PII
                                    与网络识别生效）：
                                  </>
                                )}
                              </div>
                              <Toolbar layout="inline">
                                <Select
                                  compact className="mapping-scope"
                                  aria-label={t("例外生效范围", "Allowlist scope")}
                                  value={allowScopeHostId}
                                  disabled={allowBusy}
                                  onChange={(e) => setAllowScopeHostId(e.target.value)}
                                >
                                  {observedHosts.map((h) => (
                                    <option key={h.id} value={h.id}>
                                      {t("仅主机：{name}", "Host only: {name}", {
                                        name: h.name,
                                      })}
                                    </option>
                                  ))}
                                </Select>
                                <Button
                                  variant="primary" size="sm"
                                  loading={allowBusy} disabled={!observedHosts.some((host) => host.id === allowScopeHostId)}
                                  onClick={() =>
                                    void addAllowFromAlias(item.alias, allowScopeHostId)
                                  }
                                >
                                  {allowBusy
                                    ? t("保存中…", "Saving…")
                                    : t("确认加入例外", "Add to allowlist")}
                                </Button>
                                <Button
                                  size="sm"
                                  disabled={allowBusy}
                                  onClick={() => setAllowConfirmAlias("")}
                                >
                                  {t("取消", "Cancel")}
                                </Button>
                              </Toolbar>
                            </div>
                          )}

                        {revErr && (
                          <div className="msg-error" role="alert">
                            {translateBackendText(revErr, locale)}
                          </div>
                        )}
                      </article>
                    );
                  })}
                </div>
              </article>
            );
          })}
        </div>
      )}

      {(offset > 0 || page?.has_more) && (
        <div className="pv-pagination">
          <span className="footnote num">
            {t(
              "第 {start}–{end} 条 / 共 {total} 条",
              "{start}–{end} of {total}",
              {
                start: offset + 1,
                end: Math.min(offset + items.length, total),
                total: formatCount(total),
              },
            )}
          </span>
          <Toolbar layout="inline">
            <Button
              size="sm"
              loading={pendingLoad === "previous"}
              disabled={loading || offset === 0}
              onClick={() => {
                setPendingLoad("previous");
                clearAllReveals();
                void load(Math.max(0, offset - PAGE_SIZE));
              }}
            >
              {t("上一页", "Previous")}
            </Button>
            <Button
              size="sm"
              loading={pendingLoad === "next"}
              disabled={loading || !page?.has_more}
              onClick={() => {
                setPendingLoad("next");
                clearAllReveals();
                void load(offset + PAGE_SIZE);
              }}
            >
              {t("下一页", "Next")}
            </Button>
          </Toolbar>
        </div>
      )}
    </div>
  );
}
