import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { desktopCall, errorText, type TerminalSession } from "../../api";
import { EmptyState } from "../../shared/ui/EmptyState";
import { Icon } from "../../shared/ui/Icon";
import {
  useCoreDataStore,
  useFeedbackStore,
  usePreferencesStore,
} from "../../app/state/coreStore";
import { dateBucketLabel, groupByDateBucket } from "../../shared/lib/timeGroups";
import { formatDateLocale, translateBackendText, useI18n, message, useMessageState } from "../../shared/i18n";
import { TerminalReplay } from "./TerminalReplay";
import type { SettingsTab } from "../settings/SettingsSheet";

export function TerminalHistoryTab({
  visible,
  switcher,
  onOpenSettings,
}: {
  visible: boolean;
  switcher: React.ReactNode;
  onOpenSettings?: (tab?: SettingsTab) => void;
}) {
  const { t, locale } = useI18n();
  const snapshot = useCoreDataStore((s) => s.snapshot);
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const copyText = useFeedbackStore((s) => s.copyText);
  const workspace = activeWorkspaceId;
  const setWorkspace = usePreferencesStore((s) => s.setActiveWorkspaceId);
  const [host, setHost] = useState("");
  const [keyword, setKeyword] = useState("");
  const [items, setItems] = useState<TerminalSession[]>([]);
  const [cursor, setCursor] = useState("");
  const [selectedID, setSelectedID] = useState("");
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useMessageState();
  const [detailsID, setDetailsID] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [loadVersion, setLoadVersion] = useState(0);

  const ticketRef = useRef(0);
  const loadedKeyRef = useRef("");

  useEffect(() => {
    setHost("");
  }, [activeWorkspaceId]);

  const load = useCallback(
    async (after = ""): Promise<boolean> => {
      const ticket = ++ticketRef.current;
      setLoading(true);
      setError("");
      try {
        const page = await desktopCall("TerminalHistory", {
          workspace_id: workspace,
          host_id: host,
          page_token: after,
          limit: 50,
        });
        if (ticket !== ticketRef.current) return false;
        setItems((prev) => {
          const map = new Map(
            (after ? prev : []).map((v) => [v.terminal.id, v]),
          );
          for (const v of page.items ?? []) map.set(v.terminal.id, v);
          return [...map.values()];
        });
        setCursor(page.next_page_token ?? "");
        return true;
      } catch (e) {
        if (ticket === ticketRef.current) setError(errorText(e));
        return false;
      } finally {
        if (ticket === ticketRef.current) setLoading(false);
      }
    },
    [workspace, host],
  );

  useEffect(() => {
    if (!visible) return;
    const key = `${workspace}:${host}:${loadVersion}`;
    if (loadedKeyRef.current === key) return;
    let active = true;
    setItems([]);
    setSelectedID("");
    setCursor("");
    setConfirm(false);
    void load().then((ok) => {
      if (active && ok) loadedKeyRef.current = key;
    });
    return () => {
      active = false;
      ticketRef.current++;
    };
  }, [load, loadVersion, visible, workspace, host]);

  const selected = items.find((v) => v.terminal.id === selectedID);
  const q = keyword.trim().toLocaleLowerCase();
  const filtered = useMemo(
    () =>
      items.filter((v) =>
        `${v.host_name} ${v.address} ${v.terminal.id}`
          .toLocaleLowerCase()
          .includes(q),
      ),
    [items, q],
  );
  const selectedWorkspace = snapshot?.workspaces.find((w) => w.id === workspace);
  const hosts = [
    ...(snapshot?.hosts ?? []),
    ...(snapshot?.deleted_hosts ?? []).map((h) => ({
      ...h,
      name: t("{name}（已删除）", "{name} (deleted)", { name: h.name }),
    })),
  ].filter(
    (h) => !workspace || Boolean(selectedWorkspace?.host_ids.includes(h.id)),
  );

  async function purge() {
    if (!selected || busy) return;
    setBusy(true);
    setError("");
    try {
      await desktopCall("PurgeTerminalHistory", selected.terminal.id);
      setSelectedID("");
      setConfirm(false);
      await load();
      pushToast(message("终端历史已删除", "Terminal history deleted"));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  const dateLocale = formatDateLocale(locale);
  const timeRange = useMemo(() => new Intl.DateTimeFormat(dateLocale, {
    dateStyle: "short", timeStyle: "short", hour12: false,
  }), [dateLocale]);
  const hasActiveFilter =
    Boolean(keyword.trim()) || Boolean(workspace) || Boolean(host);

  return (
    <div
      className="page-wrap history-subpage terminal-history-page"
      hidden={!visible}
      aria-label={t("交互终端历史", "Terminal history")}
    >
      <div className="history-topbar">
        <div className="history-topbar-left">
          <h1 className="page-title">{t("任务与回放", "Jobs & Replay")}</h1>
          {switcher}
        </div>
        <div className="history-topbar-actions">
          {onOpenSettings && (
            <button
              type="button"
              className="btn plain sm"
              onClick={() => onOpenSettings("general")}
              title={t(
                "前往通用设置调整输出日志与终端记录的保留天数及容量上限",
                "Open General settings to adjust retention days and storage limits for logs and terminal history",
              )}
            >
              <Icon name="settings" className="sm" />
              <span>{t("日志保留设置", "Log retention")}</span>
            </button>
          )}
          <button
            type="button"
            className="btn plain sm"
            disabled={loading || busy}
            onClick={() => setLoadVersion((n) => n + 1)}
          >
            <Icon name="refresh" className="sm" />
            <span>{t("刷新历史", "Refresh")}</span>
          </button>
        </div>
      </div>

      {error && (
        <div className="global-alert error" role="alert">
          <span className="global-alert-text">{error}</span>
          <button
            type="button"
            className="btn sm"
            disabled={loading || busy}
            onClick={() => void load()}
          >
            {t("重试列表", "Retry")}
          </button>
        </div>
      )}

      <div className="md-split">
        <div
          className="md-list-pane"
          aria-label={t("分页终端历史", "Terminal history list")}
          aria-busy={loading}
        >
          <div className="terminal-history-filters">
            <div className="sb-filter-box history-search-box">
              <Icon name="search" className="sm" />
              <input
                aria-label={t("搜索已加载终端历史", "Search loaded terminal history")}
                placeholder={t("搜索主机或地址…", "Search host or address…")}
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
              />
            </div>
            <div className="terminal-history-scope">
              <select
                className="native-input history-select"
                aria-label={t("终端历史项目", "Terminal history workspace")}
                title={t("全部项目（含已删除主机）", "All workspaces (including deleted hosts)")}
                value={workspace}
                disabled={busy}
                onChange={(e) => {
                  setWorkspace(e.target.value);
                  setHost("");
                }}
              >
                <option value="">{t("全部项目", "All workspaces")}</option>
                {snapshot?.workspaces.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name}
                  </option>
                ))}
                {workspace && !selectedWorkspace && <option value={workspace}>{t("项目已删除", "Deleted project")}</option>}
              </select>
              <select
                className="native-input history-select"
                aria-label={t("终端历史主机", "Terminal history host")}
                value={host}
                disabled={busy}
                onChange={(e) => setHost(e.target.value)}
              >
                <option value="">{t("全部主机", "All hosts")}</option>
                {hosts.map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.name}
                  </option>
                ))}
              </select>
            </div>
            {hasActiveFilter && (
              <button
                type="button"
                className="link-btn subtle history-reset-btn"
                disabled={busy}
                onClick={() => {
                  setKeyword("");
                  setWorkspace("");
                  setHost("");
                }}
              >
                {t("重置筛选", "Reset filters")}
              </button>
            )}
          </div>
          <div className="md-list-scroll">
            {groupByDateBucket(filtered, (v) => v.terminal.created_at).map(
              ({ bucket, items: bucketItems }) => (
                <div key={bucket}>
                  <div className="time-group-head">{dateBucketLabel(bucket)}</div>
                  {bucketItems.map((v) => {
                    const interrupted = v.interrupted || Boolean(v.terminal.error);
                    const dotState =
                      v.terminal.state !== "closed"
                        ? "ready"
                        : interrupted
                          ? "failed"
                          : "";
                    return (
                      <button
                        type="button"
                        key={v.terminal.id}
                        className={`feed-item ${selectedID === v.terminal.id ? "active" : ""}`}
                        aria-pressed={selectedID === v.terminal.id}
                        disabled={busy}
                        onClick={() => {
                          setSelectedID(v.terminal.id);
                          setConfirm(false);
                        }}
                      >
                        <div className="feed-top">
                          <span className="feed-title">{v.host_name}</span>
                          <span className="feed-right">
                            <span className={`feed-tag ${dotState}`}>
                              {v.terminal.state !== "closed" ? t("录制中", "Recording")
                                : interrupted ? t("异常退出", "Interrupted") : t("已结束", "Ended")}
                            </span>
                          </span>
                        </div>
                        <div className="feed-sub">
                          {v.terminal.created_by_ai
                            ? t("AI 终端", "AI terminal")
                            : t("人工终端", "Human terminal")}{" "}
                          ·{" "}
                          <time dateTime={v.terminal.created_at} title={new Date(v.terminal.created_at).toLocaleString(dateLocale)}>
                            {timeRange.format(new Date(v.terminal.created_at))}
                          </time>
                        </div>
                      </button>
                    );
                  })}
                </div>
              ),
            )}
            {!loading && !filtered.length && !error && (
              <div className="sb-empty">
                {q
                  ? t("没有匹配的已加载终端", "No matching loaded terminals")
                  : t(
                      "暂无终端历史，新建终端后自动记录",
                      "No terminal history yet; new terminals are recorded automatically",
                    )}
              </div>
            )}
            {loading && (
              <div className="sb-empty" role="status">
                {t("正在读取终端历史…", "Loading terminal history…")}
              </div>
            )}
            {cursor && (
              <button
                type="button"
                className="btn sm"
                style={{ margin: "6px" }}
                disabled={loading || busy}
                onClick={() => void load(cursor)}
              >
                {t("加载更多终端", "Load more")}
              </button>
            )}
          </div>
        </div>

        <section
          className="md-detail-pane terminal-history-detail"
          aria-label={t("终端历史详情", "Terminal history details")}
        >
          {selected ? (
            <>
              <header className="terminal-history-heading">
                <div className="terminal-history-title-group">
                  <Icon name="terminal" />
                  <h3>{selected.host_name}</h3>
                  <span className="terminal-readonly"><Icon name="lock" className="sm" />{t("只读回放", "Read-only replay")}</span>
                  {(selected.interrupted || (selected.terminal.state === "closed" && selected.terminal.error)) && (
                    <span className="terminal-interrupted">{t("异常退出", "Interrupted")}</span>
                  )}
                </div>
                <div className="terminal-history-actions">
                  <button type="button" className="btn plain sm"
                    aria-expanded={detailsID === selected.terminal.id}
                    onClick={() => setDetailsID(detailsID === selected.terminal.id ? "" : selected.terminal.id)}>
                    {t("会话详情", "Session details")}
                    <Icon name={detailsID === selected.terminal.id ? "chevronDown" : "chevron"} className="sm" />
                  </button>
                  <button
                    type="button"
                    className="tb-icon terminal-history-delete"
                    aria-label={t("删除终端历史…", "Delete history…")}
                    disabled={busy || selected.terminal.state !== "closed"}
                    title={
                      selected.terminal.state !== "closed"
                        ? t(
                            "活动终端结束后才可删除历史",
                            "End the active terminal before deleting its history",
                          )
                        : t("永久删除本条终端历史", "Permanently delete this terminal history")
                    }
                    onClick={() => setConfirm((v) => !v)}
                  >
                    <Icon name="trash" />
                  </button>
                </div>
                <div className="terminal-history-summary">
                  <code>{selected.user}@{selected.address}:{selected.port}</code>
                  <span className="num">
                    {selected.ended_at && !selected.interrupted
                      ? timeRange.formatRange(new Date(selected.terminal.created_at), new Date(selected.ended_at))
                      : timeRange.format(new Date(selected.terminal.created_at))}
                  </span>
                </div>
              </header>

              {confirm && (
                <div className="msg-warn" role="alert">
                  <p style={{ margin: 0 }}>
                    {t(
                      "永久删除本条会话元数据和已保存输出，无法恢复。",
                      "Permanently delete this session's metadata and saved output. This cannot be undone.",
                    )}
                  </p>
                  <div className="inline-actions" style={{ marginTop: "8px" }}>
                    <button
                      type="button"
                      className="btn sm danger"
                      disabled={busy}
                      onClick={() => void purge()}
                    >
                      {t("确认删除终端历史", "Delete terminal history")}
                    </button>
                    <button
                      type="button"
                      className="btn sm"
                      disabled={busy}
                      onClick={() => setConfirm(false)}
                    >
                      {t("取消", "Cancel")}
                    </button>
                  </div>
                </div>
              )}

              {detailsID === selected.terminal.id && (
                <dl className="terminal-history-meta">
                  <dt>{t("创建方式", "Created by")}</dt>
                  <dd>{selected.terminal.created_by_ai ? t("AI 创建", "AI") : t("人工创建", "Human")}</dd>
                  <dt>{t("开始时间", "Started")}</dt>
                  <dd>{new Date(selected.terminal.created_at).toLocaleString(dateLocale)}</dd>
                  <dt>{selected.interrupted ? t("恢复记录时间", "Recovered at") : t("结束时间", "Ended")}</dt>
                  <dd>{selected.ended_at ? new Date(selected.ended_at).toLocaleString(dateLocale)
                    : selected.terminal.state === "closed" ? t("未确认", "Unconfirmed") : t("仍在运行", "Still running")}</dd>
                  <dt>{t("终端 ID", "Terminal ID")}</dt>
                  <dd>
                    <button type="button" className="link-btn subtle mono"
                      title={t("点击复制：{id}", "Click to copy: {id}", { id: selected.terminal.id })}
                      onClick={() => void copyText(selected.terminal.id, message("已复制终端 ID", "Copied terminal ID"))}>
                      {selected.terminal.id}<Icon name="copy" className="sm" />
                    </button>
                  </dd>
                </dl>
              )}

              {selected.terminal.error && (
                <p className="msg-error" role="status">
                  {t("会话结束原因：{message}", "Session ended: {message}", {
                    message: translateBackendText(
                      selected.terminal.error.message,
                      locale,
                    ),
                  })}
                </p>
              )}

              <TerminalReplay key={selected.terminal.id} session={selected} />
            </>
          ) : (
            <EmptyState icon="clock" title={t("选择一条终端历史", "Select a terminal session")}>
              {t(
                "点击左侧记录查看保存的终端屏幕。",
                'Select a record on the left to view its saved terminal screen.',
              )}
            </EmptyState>
          )}
        </section>
      </div>
    </div>
  );
}
