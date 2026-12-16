import { jobFeedSummary, jobStatusTone } from "./jobFeedSummary";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  desktopCall,
  errorText,
  jobName,
  labels,
  terminal as isTerminalState,
  type Host,
  type Job,
} from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { formatDateLocale, useI18n, type Locale, useMessageState } from "../../shared/i18n";
import type { SettingsTab } from "../settings/SettingsSheet";
import {
  useCoreActions,
  useCoreDataStore,
  usePreferencesStore,
} from "../../app/state/coreStore";
import { useNavigationStore, useSessionsStore } from "../../app/state/tabsStore";
import { dateBucketLabel, groupByDateBucket } from "../../shared/lib/timeGroups";
import { FileBackups } from "../files/FileBackups";
import { JobDetailPane } from "./JobDetailPane";
import { ReportExport } from "./ReportExport";
import { TerminalHistoryTab } from "../terminal/TerminalHistoryTab";

const HISTORY_STATES = [
  "pending_approval",
  "running",
  "queued",
  "preparing",
  "cancelling",
  "succeeded",
  "failed",
  "cancelled",
  "unknown",
  "expired",
  "rejected",
] as const;

const shortTime = (date: string, locale: Locale) => {
  const d = new Date(date);
  const now = new Date();
  const hhmm = d.toLocaleTimeString(formatDateLocale(locale), {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
  if (
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate()
  ) {
    return hhmm;
  }
  return `${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")} ${hhmm}`;
};

export function HistoryTab({
  visible,
  onOpenSettings,
}: {
  visible: boolean;
  onOpenSettings?: (tab?: SettingsTab) => void;
}) {
  const { t } = useI18n();
  const taskTargetNonce = useNavigationStore((s) => s.taskTarget?.nonce ?? 0);
  const [kind, setKind] = useState<"jobs" | "terminals">("jobs");
  const [mountedTerminals, setMountedTerminals] = useState(false);

  useEffect(() => {
    if (taskTargetNonce > 0) {
      setKind("jobs");
    }
  }, [taskTargetNonce]);

  const selectKind = (next: "jobs" | "terminals") => {
    if (next === "terminals") setMountedTerminals(true);
    setKind(next);
  };

  const switcher = (
    <div className="seg history-seg" role="group" aria-label={t("记录类型", "Record type")}>
      <button
        type="button"
        className={kind === "jobs" ? "active" : ""}
        aria-pressed={kind === "jobs"}
        onClick={() => selectKind("jobs")}
      >
        {t("AI 任务", "AI jobs")}
      </button>
      <button
        type="button"
        className={kind === "terminals" ? "active" : ""}
        aria-pressed={kind === "terminals"}
        onClick={() => selectKind("terminals")}
      >
        {t("交互终端", "Terminals")}
      </button>
    </div>
  );

  return (
    <div className="history-page" hidden={!visible}>
      <UnifiedJobsView
        visible={visible && kind === "jobs"}
        switcher={switcher}
        onOpenSettings={onOpenSettings}
      />
      {mountedTerminals && (
        <TerminalHistoryTab
          visible={visible && kind === "terminals"}
          switcher={switcher}
          onOpenSettings={onOpenSettings}
        />
      )}
    </div>
  );
}

function UnifiedJobsView({
  visible,
  switcher,
  onOpenSettings,
}: {
  visible: boolean;
  switcher: React.ReactNode;
  onOpenSettings?: (tab?: SettingsTab) => void;
}) {
  const { t, locale } = useI18n();
  const hosts = useCoreDataStore((s) => s.snapshot?.hosts);
  const deletedHosts = useCoreDataStore((s) => s.snapshot?.deleted_hosts);
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const snapshotJobs = useCoreDataStore((s) => s.snapshot?.jobs);
  const snapshotPending = useCoreDataStore(
    (s) => s.snapshot?.pending_approvals,
  );
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const activeWorkspaceId = usePreferencesStore((s) => s.activeWorkspaceId);
  const { refresh } = useCoreActions();

  const taskTarget = useNavigationStore((s) => s.taskTarget);
  const clearTaskReturnHost = useNavigationStore((s) => s.clearTaskReturnHost);
  const setSelectedTaskJobId = useNavigationStore(
    (s) => s.setSelectedTaskJobId,
  );
  const focusSession = useSessionsStore((s) => s.focusSession);

  const workspaceID = activeWorkspaceId;
  const setWorkspaceID = usePreferencesStore((s) => s.setActiveWorkspaceId);
  const [hostID, setHostID] = useState("");
  const [state, setState] = useState("");
  const [archive, setArchive] = useState("active");
  const [keyword, setKeyword] = useState("");
  const [items, setItems] = useState<Job[]>([]);
  const [cursor, setCursor] = useState("");
  const [pinnedJobId, setPinnedJobId] = useState(() => useNavigationStore.getState().selectedTaskJobId);
  const [selectedID, setSelectedID] = useState(() => useNavigationStore.getState().selectedTaskJobId);
  const [error, setError] = useMessageState();
  const [loading, setLoading] = useState(false);

  const reqTicketRef = useRef(0);
  const loadedFilterRef = useRef<typeof load | null>(null);
  const prevActiveWsRef = useRef(activeWorkspaceId);
  const handledTargetNonceRef = useRef(0);

  // Sync sidebar workspace changes after mount without clobbering explicit host jumps.
  useEffect(() => {
    if (prevActiveWsRef.current === activeWorkspaceId) return;
    prevActiveWsRef.current = activeWorkspaceId;
    setHostID("");
    setPinnedJobId("");
    setSelectedID("");
    clearTaskReturnHost();
  }, [activeWorkspaceId, clearTaskReturnHost]);

  // Apply targeted jumps from host tabs, approval dock, inspector, remote file, or command palette.
  useEffect(() => {
    if (!taskTarget || taskTarget.nonce === handledTargetNonceRef.current) {
      return;
    }
    handledTargetNonceRef.current = taskTarget.nonce;
    setHostID(taskTarget.hostId);
    setArchive("active");
    setState("");
    setKeyword("");
    setPinnedJobId(taskTarget.jobId);
    setSelectedID(taskTarget.jobId);
  }, [taskTarget]);

  const workspaceList = workspaces ?? [];
  const activeWs = workspaceList.find((w) => w.id === workspaceID);

  const allHostNames = useMemo(
    () =>
      new Map([
        ...(hosts ?? []).map((h) => [h.id, h.name] as const),
        ...(deletedHosts ?? []).map(
          (h) =>
            [h.id, t("{name}（已删除）", "{name} (Deleted)", { name: h.name })] as const,
        ),
      ]),
    [hosts, deletedHosts, t],
  );

  const filterHosts = useMemo(() => {
    const all = [
      ...(hosts ?? []).map((h) => ({ id: h.id, name: h.name })),
      ...(deletedHosts ?? []).map((h) => ({
        id: h.id,
        name: t("{name}（已删除）", "{name} (Deleted)", { name: h.name }),
      })),
    ];
    if (!activeWs) return workspaceID ? [] : all;
    return all.filter((h) => activeWs.host_ids.includes(h.id));
  }, [hosts, deletedHosts, activeWs, workspaceID, t]);

  const backendStateFilter = state === "active" ? "" : state;

  const load = useCallback(
    async (after = ""): Promise<boolean> => {
      const ticket = ++reqTicketRef.current;
      setLoading(true);
      setError("");
      try {
        const page = await desktopCall("Jobs", {
          workspace_id: workspaceID,
          host_id: hostID,
          state: backendStateFilter,
          archive,
          limit: 50,
          page_token: after,
        });
        if (ticket !== reqTicketRef.current) return false;
        setItems((prev) => {
          const map = new Map((after ? prev : []).map((j) => [j.job_id, j]));
          for (const j of page.items ?? []) map.set(j.job_id, j);
          return [...map.values()];
        });
        setCursor(page.next_page_token ?? "");
        return true;
      } catch (err) {
        if (ticket === reqTicketRef.current) setError(errorText(err));
        return false;
      } finally {
        if (ticket === reqTicketRef.current) setLoading(false);
      }
    },
    [workspaceID, hostID, backendStateFilter, archive],
  );

  useEffect(() => {
    if (!visible) return;
    if (loadedFilterRef.current === load) return;
    let active = true;
    setItems([]);
    setCursor("");
    void load().then((ok) => {
      if (active && ok) loadedFilterRef.current = load;
    });
    return () => {
      active = false;
      reqTicketRef.current++;
    };
  }, [load, visible]);

  // Merge paginated DB records with live snapshot jobs so active & newly arrived tasks appear immediately.
  const mergedItems = useMemo(() => {
    const map = new Map<string, Job>();
    for (const j of items) {
      if (state === "active" && isTerminalState(j.state)) continue;
      map.set(j.job_id, j);
    }

    if (archive !== "archived") {
      const wsHostSet = workspaceID ? new Set(activeWs?.host_ids ?? []) : null;
      const livePool = [
        ...(snapshotJobs ?? []),
        ...(snapshotPending ?? []),
      ];
      for (const live of livePool) {
        if (live.archived) continue;
        if (wsHostSet && !wsHostSet.has(live.host_id)) continue;
        if (hostID && live.host_id !== hostID) continue;
        if (state === "active" && isTerminalState(live.state)) continue;
        if (state && state !== "active" && live.state !== state) continue;
        const existing = map.get(live.job_id);
        if (
          existing &&
          existing.resolved_manually &&
          !live.resolved_manually
        ) {
          continue;
        }
        map.set(live.job_id, live);
      }
    }

    return [...map.values()].sort(
      (a, b) =>
        new Date(b.created_at).getTime() - new Date(a.created_at).getTime(),
    );
  }, [items, snapshotJobs, snapshotPending, activeWs, workspaceID, hostID, state, archive]);

  const visibleItems = useMemo(() => {
    const q = keyword.trim().toLocaleLowerCase();
    if (!q) return mergedItems;
    return mergedItems.filter((j) => {
      const hName = allHostNames.get(j.host_id) ?? j.host_id;
      return `${jobName(j)} ${j.job_id} ${j.idempotency_key} ${j.caller} ${hName}`
        .toLocaleLowerCase()
        .includes(q);
    });
  }, [mergedItems, keyword, allHostNames, locale]);

  const { activeItems, historyItems } = useMemo(() => {
    const active: Job[] = [];
    const history: Job[] = [];
    for (const j of visibleItems) {
      if (!isTerminalState(j.state)) active.push(j);
      else history.push(j);
    }
    active.sort((a, b) => {
      if (a.state === "pending_approval" && b.state !== "pending_approval") {
        return -1;
      }
      if (b.state === "pending_approval" && a.state !== "pending_approval") {
        return 1;
      }
      return (
        new Date(b.created_at).getTime() - new Date(a.created_at).getTime()
      );
    });
    return { activeItems: active, historyItems: history };
  }, [visibleItems]);

  // Keep a valid job selected without overriding an explicitly pinned job.
  useEffect(() => {
    if (pinnedJobId && selectedID === pinnedJobId) return;
    if (!visible || loading || loadedFilterRef.current !== load) return;
    if (visibleItems.length === 0) {
      if (selectedID) setSelectedID("");
      return;
    }
    if (!selectedID || !visibleItems.some((j) => j.job_id === selectedID)) {
      const next = activeItems[0] ?? historyItems[0];
      if (next) setSelectedID(next.job_id);
    }
  }, [visible, loading, load, visibleItems, activeItems, historyItems, selectedID, pinnedJobId]);

  useEffect(() => {
    if (visible) setSelectedTaskJobId(selectedID);
  }, [visible, selectedID, setSelectedTaskJobId]);

  const selectedJob = useMemo(() => {
    if (!selectedID) return undefined;
    return (
      visibleItems.find((j) => j.job_id === selectedID) ??
      snapshotJobs?.find((j) => j.job_id === selectedID) ??
      snapshotPending?.find((j) => j.job_id === selectedID)
    );
  }, [selectedID, visibleItems, snapshotJobs, snapshotPending]);

  const selectedHost = selectedJob
    ? hostMap.get(selectedJob.host_id)
    : hostID
      ? hostMap.get(hostID)
      : undefined;
  const selectedHostLabel = selectedJob
    ? (allHostNames.get(selectedJob.host_id) ?? selectedJob.host_id)
    : selectedHost?.name ?? "—";

  const returnHost =
    taskTarget?.returnHostId ? hostMap.get(taskTarget.returnHostId) : undefined;

  const handleJobUpdated = useCallback((updated: Job) => {
    setItems((prev) =>
      prev.some((j) => j.job_id === updated.job_id)
        ? prev.map((j) => (j.job_id === updated.job_id ? updated : j))
        : [updated, ...prev],
    );
  }, []);

  const handleHistoryChanged = useCallback(
    async (purged: boolean) => {
      if (purged) {
        setPinnedJobId("");
        setSelectedID("");
      }
      await load();
      await refresh();
    },
    [load, refresh],
  );

  const handleOpenHostTerminal = useCallback(
    (host: Host) => {
      clearTaskReturnHost();
      focusSession(host.id, "terminal");
    },
    [clearTaskReturnHost, focusSession],
  );

  const hasActiveFilter =
    Boolean(keyword.trim()) ||
    Boolean(workspaceID) ||
    Boolean(hostID) ||
    archive !== "active" ||
    Boolean(state);

  const showPinnedFallback = Boolean(
    pinnedJobId && !visibleItems.some((j) => j.job_id === pinnedJobId),
  );

  const renderFeedRow = (j: Job) => (
    <button
      key={j.job_id}
      type="button"
      className={`feed-item ${selectedID === j.job_id ? "active" : ""}`}
      onClick={() => {
        setPinnedJobId("");
        setSelectedID(j.job_id);
      }}
    >
      <div className="feed-top">
        <span className="feed-title">{jobName(j)}</span>
        <span className="feed-right">
          {hostID ? (
            <time className="feed-tag num">{shortTime(j.created_at, locale)}</time>
          ) : (
            <span className="feed-tag">
              {allHostNames.get(j.host_id) ?? j.host_id}
            </span>
          )}
          <span className={`sdot ${jobStatusTone(j)}`} />
        </span>
      </div>
      <div className="feed-sub">
        {jobFeedSummary(j)}
        {j.archived ? t(" · 已归档", " · Archived") : ""}
      </div>
    </button>
  );

  return (
    <div
      className="page-wrap history-subpage"
      hidden={!visible}
      aria-label={t("任务与回放", "Jobs & replay")}
    >
      <div className="history-topbar">
        <div className="history-topbar-left">
          <h1 className="page-title">{t("任务与回放", "Jobs & Replay")}</h1>
          {switcher}
          {returnHost && (
            <button
              type="button"
              className="task-return-pill"
              title={t("返回「{name}」会话终端", "Return to \"{name}\" terminal session", {
                name: returnHost.name,
              })}
              onClick={() => {
                clearTaskReturnHost();
                focusSession(returnHost.id);
              }}
            >
              <Icon name="chevron" className="sm icon-left" />
              <span>{t("返回「{name}」", "Back to \"{name}\"", { name: returnHost.name })}</span>
            </button>
          )}
          <div className="sb-filter-box history-search-box">
            <Icon name="search" className="sm" />
            <input
              aria-label={t("按关键字搜索任务", "Search jobs by keyword")}
              placeholder={t("搜索任务名或主机…", "Search job name or host...")}
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
            />
          </div>
        </div>
        <div className="history-topbar-actions">
          <ReportExport jobs={mergedItems} workspaceID={workspaceID} />
          <FileBackups hostID={hostID} />
          {onOpenSettings && (
            <button
              type="button"
              className="btn sm"
              onClick={() => onOpenSettings("general")}
              title={t(
                "前往通用设置调整输出日志与终端记录的保留天数及容量上限",
                "Open general settings to configure retention days and storage limits for job output and terminal logs",
              )}
            >
              <Icon name="settings" className="sm" />
              <span>{t("日志保留设置", "Retention settings")}</span>
            </button>
          )}
          <button
            type="button"
            className="btn sm"
            disabled={loading}
            onClick={() => void load()}
          >
            <Icon name="refresh" className="sm" />
            <span>{t("刷新", "Refresh")}</span>
          </button>
        </div>
      </div>

      <div className="history-filterbar">
        <div className="history-filters">
          <select
            className="native-input history-select"
            aria-label={t("项目范围", "Project scope")}
            title={t("全部项目（含已删除主机）", "All projects (including deleted hosts)")}
            value={workspaceID}
            onChange={(e) => {
              setWorkspaceID(e.target.value);
              setHostID("");
              setPinnedJobId("");
              clearTaskReturnHost();
            }}
          >
            <option value="">{t("全部项目", "All projects")}</option>
            {workspaceList.map((w) => (
              <option key={w.id} value={w.id}>
                {w.name}
              </option>
            ))}
            {workspaceID && !activeWs && <option value={workspaceID}>{t("项目已删除", "Deleted project")}</option>}
          </select>
          <select
            className="native-input history-select"
            aria-label={t("主机筛选", "Filter by host")}
            value={hostID}
            onChange={(e) => {
              setHostID(e.target.value);
              setPinnedJobId("");
              if (!e.target.value || e.target.value !== taskTarget?.returnHostId) {
                clearTaskReturnHost();
              }
            }}
          >
            <option value="">{t("全部主机", "All hosts")}</option>
            {filterHosts.map((h) => (
              <option key={h.id} value={h.id}>
                {h.name}
              </option>
            ))}
          </select>
          <select
            className="native-input history-select"
            aria-label={t("归档筛选", "Filter by archive status")}
            value={archive}
            onChange={(e) => {
              setArchive(e.target.value);
              setPinnedJobId("");
            }}
          >
            <option value="active">{t("未归档", "Active")}</option>
            <option value="archived">{t("已归档", "Archived")}</option>
            <option value="all">{t("全部记录", "All records")}</option>
          </select>
          <select
            className="native-input history-select"
            aria-label={t("状态筛选", "Filter by status")}
            value={state}
            onChange={(e) => {
              setState(e.target.value);
              setPinnedJobId("");
            }}
          >
            <option value="">{t("全部状态", "All statuses")}</option>
            <option value="active">{t("进行中与待审批", "Active & pending approval")}</option>
            {HISTORY_STATES.map((s) => (
              <option key={s} value={s}>
                {labels[s] ?? s}
              </option>
            ))}
          </select>
        </div>
        {hasActiveFilter && (
          <button
            type="button"
            className="link-btn subtle history-reset-btn"
            onClick={() => {
              setKeyword("");
              setWorkspaceID("");
              setHostID("");
              setArchive("active");
              setState("");
              setPinnedJobId("");
              clearTaskReturnHost();
            }}
          >
            {t("重置筛选", "Reset filters")}
          </button>
        )}
      </div>

      {error && (
        <div className="global-alert error" role="alert">
          <span className="global-alert-text">{error}</span>
        </div>
      )}

      <div className="md-split">
        <div
          className="md-list-pane"
          aria-label={t("任务列表", "Job list")}
          aria-busy={loading}
        >
          <div className="md-list-scroll">
            {showPinnedFallback && (
              <button
                type="button"
                className={`feed-item ${selectedID === pinnedJobId ? "active" : ""}`}
                onClick={() => setSelectedID(pinnedJobId)}
              >
                <div className="feed-top">
                  <span className="feed-title">
                    {selectedJob?.job_id === pinnedJobId
                      ? jobName(selectedJob)
                      : t("正在加载任务…", "Loading job...")}
                  </span>
                  <span className="feed-right">
                    <span className="feed-tag">{t("已定位", "Pinned")}</span>
                    {selectedJob?.job_id === pinnedJobId && (
                      <span className={`sdot ${jobStatusTone(selectedJob)}`} />
                    )}
                  </span>
                </div>
                <div className="feed-sub">
                  {selectedJob?.job_id === pinnedJobId
                    ? jobFeedSummary(selectedJob)
                    : t("当前定位的任务记录", "Pinned job record")}
                </div>
              </button>
            )}

            {activeItems.length > 0 && (
              <div>
                <div className="time-group-head">
                  {t("进行中与待审批（{count}）", "Active & pending approval ({count})", {
                    count: activeItems.length,
                  })}
                </div>
                {activeItems.map(renderFeedRow)}
              </div>
            )}

            {groupByDateBucket(historyItems, (j) => j.created_at).map(
              ({ bucket, items: bucketItems }) => (
                <div key={bucket}>
                  <div className="time-group-head">{dateBucketLabel(bucket)}</div>
                  {bucketItems.map(renderFeedRow)}
                </div>
              ),
            )}

            {!loading && !visibleItems.length && !showPinnedFallback && !error && (
              <div className="sb-empty">
                {t("没有符合条件的任务记录", "No matching jobs")}
              </div>
            )}
            {loading && (
              <div className="sb-empty">{t("正在读取任务…", "Loading jobs...")}</div>
            )}
            {cursor && (
              <button
                type="button"
                className="btn sm"
                style={{ margin: "6px" }}
                disabled={loading}
                onClick={() => void load(cursor)}
              >
                {t("加载更多历史", "Load more history")}
              </button>
            )}
          </div>
        </div>

        <JobDetailPane
          jobID={selectedID}
          job={selectedJob}
          host={selectedHost}
          hostLabel={selectedHostLabel}
          visible={visible}
          onJobUpdated={handleJobUpdated}
          onHistoryChanged={handleHistoryChanged}
          onOpenHostTerminal={handleOpenHostTerminal}
        />
      </div>
    </div>
  );
}
