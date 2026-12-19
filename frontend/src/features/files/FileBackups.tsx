import { SearchInput, Toolbar } from "../../shared/patterns";
import { Button, Checkbox, Input, LinkButton, Select } from "../../shared/ui/Controls";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  desktopCall,
  errorText,
  stateLabel,
  readyConnectionsForHost,
  terminal,
  type FileApply,
  type Job,
} from "../../api";
import { Icon } from "../../shared/ui/Icon";
import { Modal } from "../../shared/patterns/Modal";
import { formatDateLocale, message, backendMessage, useMessageState, type DisplayMessage, useI18n } from "../../shared/i18n";
import { formatBytes } from "../../shared/lib/format";
import { useCoreActions, useCoreDataStore, usePreferencesStore } from "../../app/state/coreStore";
import { useNavigationStore } from "../../app/state/tabsStore";

type Backup = {
  spec: FileApply;
  host_id?: string;
  created_at: string;
  stored_bytes: number;
};
type BackupUsage = { count: number; used_bytes: number; max_bytes: number };

function localDay(value: string): string {
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "";
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
}

function localTime(value: string): string {
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "";
  return `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}:${String(date.getSeconds()).padStart(2, "0")}`;
}

const pageSize = 50;

export function FileBackupsModal({
  hostID = "",
  hostName,
  path = "",
  connectionID,
  disabled = false,
  onRolledBack,
  onClose,
}: {
  hostID?: string;
  hostName?: string;
  path?: string;
  connectionID?: string;
  disabled?: boolean;
  onRolledBack?: () => void;
  onClose: () => void;
}) {
  const { t, locale, isEn } = useI18n();
  const hosts = useCoreDataStore((s) => s.snapshot?.hosts);
  const deletedHosts = useCoreDataStore((s) => s.snapshot?.deleted_hosts);
  const connections = useCoreDataStore((s) => s.snapshot?.connections);
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  const { refresh } = useCoreActions();
  const openHostTasks = useNavigationStore((s) => s.openHostTasks);

  const [items, setItems] = useState<Backup[]>([]);
  const [total, setTotal] = useState(0);
  type LoadSource = "background" | "previous" | "next" | "refresh";
  const [pendingLoad, setPendingLoad] = useState<LoadSource | null>("background");
  const loading = pendingLoad !== null;
  const pageAction = useRef<LoadSource>("background");
  const [usage, setUsage] = useState<BackupUsage | null>(null);
  const [period, setPeriod] = useState("all");
  const activeWorkspaceID = usePreferencesStore((s) => s.activeWorkspaceId);
  const setActiveWorkspaceID = usePreferencesStore((s) => s.setActiveWorkspaceId);
  const [unassignedOnly, setUnassignedOnly] = useState(false);
  const workspaceID = !hostID ? unassignedOnly && !activeWorkspaceID ? "unassigned" : activeWorkspaceID : "";
  const setWorkspaceID = (id: string) => {
    setUnassignedOnly(id === "unassigned");
    setActiveWorkspaceID(id === "unassigned" ? "" : id);
  };
  const [query, setQuery] = useState(path);
  const [fromDate, setFromDate] = useState("");
  const [toDate, setToDate] = useState("");
  const [selection, setSelected] = useState<Set<string>>(new Set());
  const [confirmBatch, setConfirmBatch] = useState(false);
  const [page, setPage] = useState(0);
  const loadVersion = useRef(0);
  const [operation, setOperation] = useState<"select" | "batch" | "delete" | "rollback" | null>(null);
  const busy = operation !== null;
  const [rechecking, setRechecking] = useState(false);
  const [error, setError] = useMessageState();
  const [notice, setNotice] = useMessageState();
  const [confirmDeleteID, setConfirmDeleteID] = useState("");
  const [confirmRollbackID, setConfirmRollbackID] = useState("");
  const [pending, setPending] = useState<Job | null>(null);
  const [lastJob, setLastJob] = useState<{ jobId: string; hostId: string } | null>(null);
  const [checkVersion, setCheckVersion] = useState(0);
  const submission = useRef<{ signature: string; key: string } | null>(null);

  const isGlobal = !hostID;

  const deletedHostIds = useMemo(
    () => new Set((deletedHosts ?? []).map((h) => h.id)),
    [deletedHosts],
  );

  const hostNames = useMemo(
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

  const hostProjects = useMemo(() => {
    const result = new Map<string, string[]>();
    for (const workspace of workspaces ?? []) {
      for (const id of workspace.host_ids) {
        result.set(id, [...(result.get(id) ?? []), workspace.name]);
      }
    }
    return result;
  }, [workspaces]);
  const projectMembershipKey = JSON.stringify(
    (workspaces ?? []).map((workspace) => [workspace.id, [...workspace.host_ids].sort()]).sort(),
  );
  const backupMetadataKey = JSON.stringify([
    (hosts ?? []).map((host) => [host.id, host.name]).sort(),
    (deletedHosts ?? []).map((host) => [host.id, host.name]).sort(),
    (workspaces ?? []).map((workspace) => [workspace.id, workspace.name, [...workspace.host_ids].sort()]).sort(),
  ]);
  const invalidRange = period === "custom" && Boolean(fromDate && toDate && fromDate > toDate);
  const backupQuery = useMemo(() => {
    const start = new Date(); start.setHours(0, 0, 0, 0);
    start.setDate(start.getDate() - (period === "7" ? 6 : 29));
    let from: string | undefined, before: string | undefined;
    if (period === "custom") {
      if (fromDate) from = new Date(`${fromDate}T00:00:00`).toISOString();
      if (toDate) { const end = new Date(`${toDate}T00:00:00`); end.setDate(end.getDate() + 1); before = end.toISOString(); }
    } else if (period === "older") before = start.toISOString();
    else if (period !== "all") from = start.toISOString();
    return { host_id: hostID, workspace_id: isGlobal ? workspaceID : "", search: query, from, before, offset: page * pageSize, limit: pageSize };
  }, [hostID, isGlobal, workspaceID, query, period, fromDate, toDate, page]);

  const load = useCallback(async (source: LoadSource = "background") => {
    setPendingLoad(source);
    setError("");
    const version = ++loadVersion.current;
    try {
      if (invalidRange) { setItems([]); setTotal(0); return ""; }
      const [rows, capacity] = await Promise.all([
        desktopCall("FileBackups", backupQuery),
        desktopCall("FileBackupUsage"),
      ]);
      if (version !== loadVersion.current) return "";
      setItems(rows.items ?? []);
      setTotal(rows.total);
      if (page > 0 && page * pageSize >= rows.total) setPage(Math.max(0, Math.ceil(rows.total / pageSize) - 1));
      setUsage(capacity);
      return "";
    } catch (err) {
      const failure = errorText(err);
      if (version === loadVersion.current) setError(failure);
      return failure;
    } finally {
      if (version === loadVersion.current) setPendingLoad(null);
    }
  }, [backupQuery, invalidRange, backupMetadataKey, page]);

  // Clear stale rows before painting the new filters or page number.
  useLayoutEffect(() => {
    setItems([]);
    const source = pageAction.current;
    pageAction.current = "background";
    if (source === "background") setTotal(0);
    setUsage(null);
    void load(source);
    return () => {
      loadVersion.current++;
    };
  }, [load]);

  useEffect(() => { setSelected(new Set()); setConfirmBatch(false); }, [hostID, workspaceID, query, period, fromDate, toDate, projectMembershipKey]);

  const selected = selection;
  const currentPage = page;
  const pageItems = items;
  const selectAll = async (checked: boolean) => {
    setConfirmBatch(false); setConfirmDeleteID(""); setConfirmRollbackID("");
    if (!checked) { setSelected(new Set()); return; }
    setOperation("select");
    const version = loadVersion.current;
    try {
      const ids = await desktopCall("FileBackupIDs", backupQuery);
      if (version === loadVersion.current) setSelected(new Set(ids));
    } catch (err) { setError(errorText(err)); }
    finally { setOperation(null); }
  };

  const groupedPageItems = useMemo(() => {
    const groups: Array<{ day: string; items: Backup[] }> = [];
    for (const item of pageItems) {
      const day = localDay(item.created_at) || t("日期未知", "Unknown date");
      const last = groups[groups.length - 1];
      if (last && last.day === day) {
        last.items.push(item);
      } else {
        groups.push({ day, items: [item] });
      }
    }
    return groups;
  }, [pageItems, t]);

  const resetSelection = () => {
    setSelected(new Set());
    setConfirmBatch(false);
    setConfirmDeleteID("");
    setConfirmRollbackID("");
    setPage(0);
  };

  useEffect(() => {
    if (!pending) return;
    let alive = true;
    let timer: ReturnType<typeof setTimeout>;
    const check = async () => {
      try {
        const job = await desktopCall("Job", pending.job_id);
        if (!alive) return;
        if (!terminal(job.state)) {
          timer = setTimeout(() => void check(), 600);
          return;
        }
        if (job.state !== "succeeded") {
          if (job.state !== "unknown") submission.current = null;
          setPending(null);
          setNotice("");
          setError(
            (job.error?.message ? backendMessage(job.error.message) : "") ||
              message(
                "回滚操作{state}，请查看任务记录。",
                "Rollback {state}. Check job history for details.",
                { state: message(stateLabel(job.state, "zh-CN"), stateLabel(job.state, "en")) },
              ),
          );
          return;
        }
        const [rows, capacity] = await Promise.all([
          desktopCall("FileBackups", backupQuery),
          desktopCall("FileBackupUsage"),
        ]);
        if (!alive) return;
        setItems(rows.items ?? []);
        setTotal(rows.total);
        if (page > 0 && page * pageSize >= rows.total) setPage(Math.max(0, Math.ceil(rows.total / pageSize) - 1));
        setUsage(capacity);
        setPending(null);
        submission.current = null;
        setError("");
        setNotice(
          message(
            "文件回滚已完成，原备份与任务记录已保留。",
            "File rollback completed. Original backup and job history are retained.",
          ),
        );
        onRolledBack?.();
        await refresh();
      } catch (err) {
        if (alive) {
          setError(
            message(
              "回滚操作已提交，读取结果失败，请点击「重新检查结果」确认远端状态：{err}",
              "Rollback submitted, but failed to fetch status. Click \"Recheck status\" to verify the remote state: {err}",
              { err: backendMessage(errorText(err)) },
            ),
          );
        }
      }
    };
    void check().finally(() => { if (alive) setRechecking(false); });
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [pending?.job_id, checkVersion, backupQuery, onRolledBack, refresh]);

  const resolveConnId = (targetHostId: string): string => {
    if (!targetHostId || deletedHostIds.has(targetHostId)) return "";
    if (hostID && targetHostId === hostID && connectionID) return connectionID;
    return readyConnectionsForHost(connections ?? [], targetHostId)[0]?.id ?? "";
  };

  const remove = async (ids: string[]) => {
    if (busy || pending || loading || ids.length === 0) return;
    setOperation(confirmBatch ? "batch" : "delete");
    setError("");
    setNotice("");
    const deleted = new Set<string>();
    const failures: DisplayMessage[] = [];
    try {
      for (const id of ids) {
        try {
          await desktopCall("DeleteFileBackup", id);
          deleted.add(id);
          setItems((rows) => rows.filter((row) => row.spec.change_id !== id));
        } catch (err) {
          const path = items.find((row) => row.spec.change_id === id)?.spec.path ?? id;
          failures.push(message("{path}：{err}", "{path}: {err}", { path, err: backendMessage(errorText(err)) }));
        }
        setNotice(
          message("正在清理：{done} / {total}", "Purging: {done} / {total}", {
            done: deleted.size + failures.length,
            total: ids.length,
          }),
        );
      }
      setConfirmBatch(false);
      setConfirmDeleteID("");
      setSelected((previous) => new Set([...previous].filter((id) => !deleted.has(id))));
      setNotice(
        failures.length
          ? message(
              "已清理 {deleted} 条备份，{failed} 条未清理。",
              "Purged {deleted} backup(s), {failed} failed.",
              { deleted: deleted.size, failed: failures.length },
            )
          : message("已清理 {deleted} 条备份。", "Purged {deleted} backup(s).", {
              deleted: deleted.size,
            }),
      );
      const refreshError = await load();
      if (refreshError) {
        setUsage(null);
        failures.push(
          message(
            "刷新备份列表与存储用量失败：{err}",
            "Failed to refresh backups and storage usage: {err}",
            { err: backendMessage(refreshError) },
          ),
        );
      }
      const failureText = failures.map((_, i) => `{failure${i}}`).join("\n");
      setError(message(failureText, failureText, Object.fromEntries(failures.map((failure, i) => [`failure${i}`, failure]))));
    } finally {
      setOperation(null);
    }
  };

  const rollback = async (item: Backup) => {
    if (disabled || busy || pending || loading) return;
    const targetHostId = item.host_id || hostID;
    const targetConnId = resolveConnId(targetHostId);
    if (!targetConnId) {
      setError(message("请先连接该主机后再执行回滚。", "Connect to this host before rolling back."));
      return;
    }
    setOperation("rollback");
    setError("");
    setNotice("");
    try {
      const signature = JSON.stringify([
        "FileRollback",
        targetConnId,
        item.spec.change_id,
      ]);
      if (submission.current?.signature !== signature) {
        submission.current = { signature, key: crypto.randomUUID() };
      }
      const job = await desktopCall("FileRollback", {
        connection_id: targetConnId,
        idempotency_key: submission.current.key,
        id: item.spec.change_id,
      });
      setConfirmRollbackID("");
      setPending(job);
      setLastJob({ jobId: job.job_id, hostId: targetHostId });
      setNotice(
        message(
          "回滚操作已提交，正在等待远端确认…",
          "Rollback submitted; waiting for remote confirmation...",
        ),
      );
      await refresh();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setOperation(null);
    }
  };

  const isBusy = busy || Boolean(pending);
  const selectionBusy = isBusy || loading;
  const title = isGlobal
    ? t("全局加密文件备份", "All encrypted file backups")
    : hostName
      ? t("文件修改备份 · {name}", "File backups · {name}", { name: hostName })
      : t("文件修改备份", "File backups");

  const usagePct =
    usage && usage.max_bytes > 0
      ? Math.min(
          100,
          Math.max(
            usage.used_bytes > 0 ? 3 : 0,
            Math.round((usage.used_bytes / usage.max_bytes) * 100),
          ),
        )
      : 0;
  const usageTone = usagePct >= 95 ? "is-danger" : usagePct >= 80 ? "is-warn" : "";

  const hasBanners = Boolean(invalidRange || confirmBatch || notice || error);

  return (
    <Modal title={title} size="lg" className="file-backups-sheet" busy={busy} close={onClose}>
      <div className="fb-head">
        <div className="fb-summary-bar">
          <div
            className="fb-usage-group"
            title={t(
              "按加密备份的实际存储量计算占用。",
              "Usage is calculated from the actual storage size of encrypted backups.",
            )}
          >
            {usage && (
              <span className="fb-meter" aria-hidden="true">
                <span className={`fb-meter-fill ${usageTone}`} style={{ width: `${usagePct}%` }} />
              </span>
            )}
            <span
              className="fb-usage-text num"
              role="status"
              aria-label={t("备份存储用量", "Backup storage usage")}
            >
              {usage
                ? t(
                    "全局已用 {used} / {max} · {count} 条备份",
                    "Total used {used} / {max} · {count} backup(s)",
                    {
                      used: formatBytes(usage.used_bytes),
                      max: formatBytes(usage.max_bytes),
                      count: usage.count,
                    },
                  )
                : t("存储用量尚未加载", "Storage usage not loaded")}
            </span>
          </div>
          <span
            className="fb-policy-hint"
            title={
              isGlobal
                ? t(
                    "包含全部项目及已删除主机的安全编辑与 AI 文件变更备份。已连接主机可直接回滚（需远端已安装 Python 3）；清理后无法查看改动对比或回滚，进行中的任务暂不可清理。",
                    "Includes backups from Safe Edit and AI file changes across all projects and deleted hosts. Connected hosts can roll back directly (requires Python 3 on the remote host). Purged backups cannot be diffed or rolled back; backups for active jobs cannot be purged.",
                  )
                : t(
                    "每次通过「安全编辑」或 AI 修改远端文件前都会自动留存本地加密备份。回滚前会自动核对远端文件是否被其他人改过（需远端已安装 Python 3）。",
                    "An encrypted local backup is saved before every Safe Edit or AI file change. Rollback verifies the remote file has not been modified externally (requires Python 3 on the remote host).",
                  )
            }
          >
            {isGlobal
              ? t(
                  "已连接且装有 Python 3 的主机可回滚 · 清理不可撤销",
                  "Rollback requires active connection & remote Python 3 · Purge is irreversible",
                )
              : t(
                  "自动留存修改前加密备份 · 回滚需远端 Python 3",
                  "Encrypted pre-edit backups saved automatically · Rollback requires remote Python 3",
                )}
          </span>
        </div>

        <div className="fb-filter-bar">
          {isGlobal && (
            <Select
              className="fb-select"
              aria-label={t("备份项目范围", "Backup project scope")}
              title={t(
                "按主机当前所属项目分类；无项目归属的备份可在「未归属项目」中查找。",
                "Grouped by each host's current project; backups without a project appear under \"Unassigned\".",
              )}
              value={workspaceID}
              disabled={selectionBusy}
              onChange={(event) => {
                setWorkspaceID(event.target.value);
                resetSelection();
              }}
            >
              <option value="">{t("全部项目", "All projects")}</option>
              {(workspaces ?? []).map((workspace) => (
                <option key={workspace.id} value={workspace.id}>
                  {workspace.name}
                </option>
              ))}
              {workspaceID &&
                workspaceID !== "unassigned" &&
                !workspaces?.some((workspace) => workspace.id === workspaceID) && (
                  <option value={workspaceID}>{t("项目已删除", "Deleted project")}</option>
                )}
              <option value="unassigned">
                {t("未归属项目（含已删除主机）", "Unassigned (incl. deleted hosts)")}
              </option>
            </Select>
          )}
          <Select
            className="fb-select"
            aria-label={t("备份时间范围", "Backup time range")}
            value={period}
            disabled={selectionBusy}
            onChange={(event) => {
              setPeriod(event.target.value);
              resetSelection();
            }}
          >
            <option value="all">{t("全部时间", "All time")}</option>
            <option value="7">{t("最近 7 天", "Last 7 days")}</option>
            <option value="30">{t("最近 30 天", "Last 30 days")}</option>
            <option value="older">{t("30 天前", "Older than 30 days")}</option>
            <option value="custom">{t("自定义日期", "Custom dates")}</option>
          </Select>
          <SearchInput
            type="search"
            className="fb-search"
            aria-label={t("搜索备份路径或主机", "Search backup path or host")}
            placeholder={
              isGlobal
                ? t("搜索路径、主机或项目…", "Search path, host, or project...")
                : t("搜索文件路径…", "Search file path...")
            }
            value={query}
            disabled={isBusy}
            onChange={(event) => {
              setQuery(event.target.value);
              resetSelection();
            }}
          />
          <div className="fb-filter-actions">
            {pending && (
              <Button
                size="sm"
                loading={rechecking} disabled={busy}
                onClick={() => {
                  setError("");
                  setRechecking(true);
                  setCheckVersion((v) => v + 1);
                }}
              >
                {t("重新检查结果", "Recheck status")}
              </Button>
            )}
            {lastJob && (
              <LinkButton
                onClick={() => {
                  openHostTasks(lastJob.hostId, lastJob.jobId, {
                    returnHostId: hostID || undefined,
                  });
                  onClose();
                }}
              >
                {t("查看任务记录", "View job history")}
              </LinkButton>
            )}
            <Button
              size="sm"
              loading={pendingLoad === "refresh"} disabled={selectionBusy}
              onClick={() => void load("refresh")}
            >
              {pendingLoad === "refresh" ? t("加载中…", "Loading...") : t("刷新备份列表", "Refresh")}
            </Button>
          </div>
        </div>

        {period === "custom" && (
          <div className="fb-date-row">
            <label className="fb-date-field">
              <span>{t("开始日期", "Start date")}</span>
              <Input
                type="date"
                className="fb-date-input"
                aria-label={t("备份开始日期", "Backup start date")}
                value={fromDate}
                disabled={selectionBusy}
                onChange={(event) => {
                  setFromDate(event.target.value);
                  resetSelection();
                }}
              />
            </label>
            <span className="fb-date-sep" aria-hidden="true">
              {t("至", "to")}
            </span>
            <label className="fb-date-field">
              <span>{t("结束日期", "End date")}</span>
              <Input
                type="date"
                className="fb-date-input"
                aria-label={t("备份结束日期", "Backup end date")}
                value={toDate}
                disabled={selectionBusy}
                onChange={(event) => {
                  setToDate(event.target.value);
                  resetSelection();
                }}
              />
            </label>
          </div>
        )}
      </div>

      {hasBanners && (
        <div className="fb-banners">
          {invalidRange && (
            <p className="msg-error" role="alert">
              {t("开始日期不能晚于结束日期。", "Start date cannot be later than end date.")}
            </p>
          )}
          {confirmBatch && (
            <div className="fb-confirm-banner">
              <p className="msg-warn" role="alert">
                {t(
                  "将永久清理所选 {count} 条备份，清理后无法查看改动对比或回滚。未决任务需要的备份会保留并说明原因。",
                  "Permanently purges {count} selected backup(s); diff and rollback will no longer be available. Backups needed by unresolved jobs will be kept with a reason.",
                  { count: selected.size },
                )}
              </p>
              <Toolbar layout="inline">
                <Button
                  variant="danger" size="sm"
                  disabled={selectionBusy || selected.size === 0}
                  loading={operation === "batch"}
                  onClick={() => void remove([...selected])}
                >
                  {t("确认清理 {count} 条备份", "Purge {count} backup(s)", {
                    count: selected.size,
                  })}
                </Button>
                <Button
                  size="sm"
                  disabled={selectionBusy}
                  onClick={() => setConfirmBatch(false)}
                >
                  {t("取消批量清理", "Cancel batch purge")}
                </Button>
              </Toolbar>
            </div>
          )}
          {(notice || error) && (
            <div className={`fb-result${error ? " has-error" : ""}`}>
              <Icon name="info" />
              <div>
                {notice && <div role="status">{notice}</div>}
                {error && <div role="alert">{error}</div>}
              </div>
            </div>
          )}
        </div>
      )}

      <div className="dialog-body fb-scroll">
        {loading && items.length === 0 && (
          <div className="fb-empty" role="status">
            {t("加载备份…", "Loading backups...")}
          </div>
        )}
        {!loading && !error && !invalidRange && total === 0 && !workspaceID && period === "all" && !query && (
          <div className="fb-empty">{t("暂无文件备份", "No file backups yet")}</div>
        )}
        {!loading && !error && total === 0 && !invalidRange && Boolean(workspaceID || period !== "all" || query) && (
          <div className="fb-empty">
            {query.trim()
              ? t("未找到匹配的备份", "No matching backups")
              : isGlobal && workspaceID
                ? t("当前项目与时间范围内暂无备份", "No backups in this project and time range")
                : t("该时间范围内暂无备份", "No backups in this time range")}
          </div>
        )}

        {groupedPageItems.map((group) => (
          <section className="fb-day-group" key={group.day}>
            <div className="fb-day-head">
              <h3 className="fb-day-title num">{group.day}</h3>
              <span className="fb-day-count num">
                {t("{count} 条", "{count} item(s)", { count: group.items.length })}
              </span>
            </div>
            <div className="inset-group fb-list">
              {group.items.map((item) => {
                const targetHostId = item.host_id || hostID;
                const targetConnId = resolveConnId(targetHostId);
                const isDeletedHost = deletedHostIds.has(targetHostId);
                const changeId = item.spec.change_id;
                const displayPath = item.spec.project_secret ? t("项目保险库 · 加密备份", "Project Vault · Encrypted backup") : item.spec.path;
                const isChecked = selected.has(changeId);
                const isConfirmRollback = confirmRollbackID === changeId;
                const isConfirmDelete = confirmDeleteID === changeId;
                const timeStr =
                  localTime(item.created_at) ||
                  new Date(item.created_at).toLocaleString(formatDateLocale(locale));
                const fullDateStr = new Date(item.created_at).toLocaleString(
                  formatDateLocale(locale),
                );

                return (
                  <div
                    className={`fb-row-wrap${isChecked ? " is-selected" : ""}${isConfirmRollback || isConfirmDelete ? " is-confirming" : ""}`}
                    key={changeId}
                  >
                    <div className="fb-row">
                      <label className="fb-check-cell">
                        <Checkbox
                          aria-label={t("选择备份 {path} {id}", "Select backup {path} {id}", {
                            path: displayPath,
                            id: changeId,
                          })}
                          checked={isChecked}
                          disabled={selectionBusy}
                          onChange={(event) => {
                            setConfirmBatch(false);
      setConfirmDeleteID("");
      setSelected((previous) => {
                              const next = new Set(previous);
                              if (event.target.checked) next.add(changeId);
                              else next.delete(changeId);
                              return next;
                            });
                            setConfirmBatch(false);
                            setConfirmDeleteID("");
                            setConfirmRollbackID("");
                          }}
                        />
                      </label>

                      <div className="fb-row-body">
                        <div className="fb-row-primary">
                          <span className="mono fb-path" title={displayPath}>
                            {displayPath}
                          </span>
                          {!item.spec.project_secret && !isDeletedHost && !targetConnId && (
                            <span
                              className="fb-chip is-offline"
                              title={t(
                                "请先连接该主机后再执行回滚",
                                "Connect to this host before rolling back",
                              )}
                            >
                              {t("未连接", "Disconnected")}
                            </span>
                          )}
                          {item.spec.binary && (
                            <span className="fb-chip">{t("二进制", "Binary")}</span>
                          )}
                        </div>

                        <div className="fb-row-meta">
                          {isGlobal && targetHostId && (
                            <>
                              <strong className="fb-host">
                                {hostNames.get(targetHostId) ?? targetHostId}
                              </strong>
                              <span className="fb-project">
                                {t("项目：{projects}", "Project: {projects}", {
                                  projects:
                                    hostProjects
                                      .get(targetHostId)
                                      ?.join(isEn ? ", " : "、") ||
                                    t("未归属项目", "Unassigned"),
                                })}
                              </span>
                              <span className="fb-dot" aria-hidden="true">·</span>
                            </>
                          )}
                          <span className="num" title={fullDateStr}>
                            {timeStr}
                          </span>
                          <span className="fb-dot" aria-hidden="true">·</span>
                          {!item.spec.project_secret && <><span className="num">
                            {t("文件 {size}", "File {size}", {
                              size: formatBytes(item.spec.size),
                            })}
                          </span>
                          <span className="fb-dot" aria-hidden="true">·</span>
                          </>}
                          <span className="num">
                            {t("备份占用 {size}", "Backup {size}", {
                              size: formatBytes(item.stored_bytes),
                            })}
                          </span>
                          {!item.spec.project_secret && !item.spec.binary && (
                            <>
                              <span className="fb-dot" aria-hidden="true">·</span>
                              <span>{t("文本", "Text")}</span>
                            </>
                          )}
                        </div>
                      </div>

                      <div className="fb-row-actions">
                        {!item.spec.project_secret && !isDeletedHost && !isConfirmRollback && (
                          <Button
                            size="sm"
                            disabled={disabled || selectionBusy || !targetConnId}
                            title={
                              targetConnId
                                ? t(
                                    "将远端文件恢复到此次修改前的内容",
                                    "Restore the remote file to its pre-edit content",
                                  )
                                : t(
                                    "请先连接该主机后再执行回滚",
                                    "Connect to this host before rolling back",
                                  )
                            }
                            onClick={() => {
                              setConfirmRollbackID(changeId);
                              setConfirmDeleteID("");
                              setConfirmBatch(false);
                            }}
                          >
                            {t("回滚此变更", "Rollback")}
                          </Button>
                        )}
                        {!isConfirmDelete && (
                          <Button
                            variant="plain-danger" size="sm"
                            disabled={selectionBusy}
                            onClick={() => {
                              setConfirmDeleteID(changeId);
                              setConfirmRollbackID("");
                              setConfirmBatch(false);
                            }}
                          >
                            {t("清理备份…", "Purge...")}
                          </Button>
                        )}
                      </div>
                    </div>

                    {isConfirmRollback && (
                      <div className="fb-inline-confirm">
                        <p className="msg-warn" role="alert">
                          {t(
                            "将覆盖服务器上的 {path}，恢复到此次变更之前的内容。请确认后再次点击回滚。",
                            "This will overwrite {path} on the server with its content before this change. Confirm to proceed.",
                            { path: displayPath },
                          )}
                        </p>
                        <Toolbar layout="inline">
                          <Button
                            variant="danger" size="sm"
                            disabled={disabled || selectionBusy || !targetConnId}
                            loading={operation === "rollback"}
                            onClick={() => void rollback(item)}
                          >
                            {t("确认回滚此文件", "Confirm rollback")}
                          </Button>
                          <Button
                            size="sm"
                            disabled={isBusy}
                            onClick={() => setConfirmRollbackID("")}
                          >
                            {t("取消回滚", "Cancel rollback")}
                          </Button>
                        </Toolbar>
                      </div>
                    )}

                    {isConfirmDelete && (
                      <div className="fb-inline-confirm">
                        <p className="msg-warn" role="alert">
                          {t(
                            "清理后将无法查看本次修改对比或回滚此文件，确定要永久删除这条备份吗？",
                            "Once purged, you will no longer be able to view the diff or roll back this file. Permanently delete this backup?",
                          )}
                        </p>
                        <Toolbar layout="inline">
                          <Button
                            variant="danger" size="sm"
                            disabled={selectionBusy}
                            loading={operation === "delete"}
                            onClick={() => void remove([changeId])}
                          >
                            {t("确认永久清理此备份", "Confirm permanent purge")}
                          </Button>
                          <Button
                            size="sm"
                            disabled={isBusy}
                            onClick={() => setConfirmDeleteID("")}
                          >
                            {t("取消清理", "Cancel")}
                          </Button>
                        </Toolbar>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </section>
        ))}
      </div>

      <div className="dialog-foot fb-foot">
        <div className="fb-foot-left">
          <label className="fb-select-all">
            <Checkbox
              aria-busy={operation === "select"}
              aria-label={t("全选筛选结果", "Select all filtered backups")}
              disabled={selectionBusy || invalidRange || total === 0}
              checked={
                total > 0 && selected.size === total
              }
              ref={(element) => {
                if (element) {
                  element.indeterminate =
                    selected.size > 0 && selected.size < total;
                }
              }}
              onChange={(event) => void selectAll(event.target.checked)}
            />
            <span>
              {t("全选（{count} 条）", "Select all ({count})", {
                count: total,
              })}
            </span>
          </label>
          <span className="footnote num">
            {t("已选 {count} 条", "{count} selected", { count: selected.size })}
          </span>
          {!confirmBatch && <Button
            size="sm" variant="danger"
            disabled={selectionBusy || selected.size === 0}
            onClick={() => {
              setNotice("");
              setConfirmBatch(true);
              setConfirmDeleteID("");
              setConfirmRollbackID("");
            }}
          >
            {t("批量清理所选备份", "Purge selected")}
          </Button>}
        </div>

        <div className="fb-foot-right">
          {total > pageSize && (
            <div className="fb-pager">
              <Button
                size="sm"
                disabled={selectionBusy || currentPage === 0}
                loading={pendingLoad === "previous"}
                onClick={() => {
                  pageAction.current = "previous";
                  setPage(currentPage - 1);
                }}
              >
                {t("上一页", "Previous")}
              </Button>
              <span className="footnote num">
                {t("第 {current} / {total} 页", "Page {current} / {total}", {
                  current: currentPage + 1,
                  total: Math.ceil(total / pageSize),
                })}
              </span>
              <Button
                size="sm"
                disabled={selectionBusy || (currentPage + 1) * pageSize >= total}
                loading={pendingLoad === "next"}
                onClick={() => {
                  pageAction.current = "next";
                  setPage(currentPage + 1);
                }}
              >
                {t("下一页", "Next")}
              </Button>
            </div>
          )}
          <Button disabled={busy} onClick={onClose}>
            {t("关闭", "Close")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

export function FileBackups({ hostID = "" }: { hostID?: string }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);

  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>
        {t("管理文件备份", "File backups")}
      </Button>
      {open && <FileBackupsModal hostID={hostID} onClose={() => setOpen(false)} />}
    </>
  );
}
