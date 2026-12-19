import { jobSummary, recordApproval, useApprovalHistory } from "../../app/state/stores/approvalHistory";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import {
  desktopCall,
  errorText,
  errorCode,
  terminal as isTerminalState,
  type Detail,
  type Host,
  type Job,
  type OutputLogStatus,
} from "../../api";
import { type ViewTab } from "./ExecutionTabs";
import { tr, useLocale, useMessageState, message } from "../../shared/i18n";
import { MAX_OUTPUT_CHARS, OutputBuffer, safeCutForward } from "../output";
import {
  useCoreActions,
  useCoreDataStore,
  useFeedbackStore,
} from "../../app/state/coreStore";

import { describeOutputStrip, canChangeHistory, canResolveManually } from "./jobDetailPresentation";
type ExecutionAction = "approve" | "reject" | "cancel";
type HistoryAction = "archive" | "purge" | "resolve" | "note";

export interface JobDetailProps {
  jobID: string;
  job?: Job;
  host?: Host;
  hostLabel: string;
  visible: boolean;
  onJobUpdated: (updated: Job) => void;
  onHistoryChanged: (targetID: string, purged: boolean) => Promise<void>;
  onOpenHostTerminal?: (host: Host) => void;
}

export function useJobDetail({
  jobID,
  job,
  host,
  hostLabel,
  visible,
  onJobUpdated,
  onHistoryChanged,
  onOpenHostTerminal,
}: JobDetailProps) {
  useLocale();
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const { action } = useCoreActions();
  const busyKeys = useFeedbackStore((s) => s.busyKeys);
  const copyText = useFeedbackStore((s) => s.copyText);
  const pushToast = useFeedbackStore((s) => s.pushToast);
  const isBusy = (key: string) => busyKeys.has(key);

  const [tab, setTab] = useState<ViewTab>("output");
  const [wrap, setWrap] = useState(true);
  const [following, setFollowing] = useState(true);
  const [followTrigger, setFollowTrigger] = useState(0);
  const [loadedDetail, setDetail] = useState<Detail | null>(null);
  const [detailError, setDetailError] = useMessageState();
  const [detailErrorCode, setDetailErrorCode] = useState("");
  const [outputVersion, setOutputVersion] = useState(0);
  const [outputHasData, setOutputHasData] = useState(false);
  const [outputTruncated, setOutputTruncated] = useState(false);
  const [outputLog, setOutputLog] = useState<OutputLogStatus | null>(null);
  const [outputPreparing, setOutputPreparing] = useState(false);
  const [outputLoading, setOutputLoading] = useState(false);
  const [pageHasMore, setPageHasMore] = useState(false);
  const [pageNext, setPageNext] = useState(0);
  const [pageCursor, setPageCursor] = useState({
    jobID: "",
    start: 0,
    previous: [] as number[],
  });
  const [reloadOutput, setReloadOutput] = useState(0);
  const outputReadKeyRef = useRef("");
  const readFrom = pageCursor.jobID === jobID ? pageCursor.start : 0;
  const previousPages = pageCursor.jobID === jobID ? pageCursor.previous : [];

  const [shownEnv, setShownEnv] = useState<Set<string>>(() => new Set());
  const [reviewedScripts, setReviewedScripts] = useState<Set<string>>(
    () => new Set(),
  );
  const [outputSearchOpen, setOutputSearchOpen] = useState(false);
  const [resolveOpen, setResolveOpen] = useState(false);
  const [resolveNote, setResolveNote] = useState("");
  const [confirmPurge, setConfirmPurge] = useState(false);
  const [execution, setExecution] = useState<{ jobID: string; kind: ExecutionAction } | null>(null);
  const [history, setHistory] = useState(new Map<string, HistoryAction>());
  const selectedJob = useRef(jobID);
  useLayoutEffect(() => {
    selectedJob.current = jobID;
    return () => { selectedJob.current = ""; };
  }, [jobID]);
  const executionAction = execution?.jobID === jobID ? execution.kind : null;
  const historyAction = history.get(jobID) ?? null;
  const historyBusy = historyAction !== null;
  const [historyError, setHistoryError] = useMessageState();

  const outputBufferRef = useRef<OutputBuffer | null>(null);
  if (!outputBufferRef.current) {
    outputBufferRef.current = new OutputBuffer(MAX_OUTPUT_CHARS);
  }
  const loadedDetailRef = useRef<Detail | null>(null);
  loadedDetailRef.current = loadedDetail;
  const latestJobPropRef = useRef<Job | undefined>(job);
  latestJobPropRef.current = job;

  // Only expose detail when it strictly matches the active jobID.
  const detail = loadedDetail?.job.job_id === jobID ? loadedDetail : null;
  const currentJob = job ?? detail?.job;
  const pendingApproval = currentJob?.state === "pending_approval";

  // Reset per-job UI state when switching to a different job.
  useEffect(() => {
    setDetail(null);
    setShownEnv(new Set());
    setReviewedScripts(new Set());
    setOutputLog(null);
    setOutputSearchOpen(false);
    setResolveOpen(false);
    setResolveNote("");
    setConfirmPurge(false);
    setHistoryError("");
    setPageCursor((cur) =>
      cur.jobID === jobID ? cur : { jobID: "", start: 0, previous: [] },
    );
    const snap = useCoreDataStore.getState().snapshot;
    const known =
      latestJobPropRef.current ??
      snap?.jobs.find((j) => j.job_id === jobID) ??
      snap?.pending_approvals.find((j) => j.job_id === jobID);
    setTab(known?.state === "pending_approval" ? "script" : "output");
  }, [jobID]);

  // Bounded streaming output & details polling for selected job (handles live, finished, and deleted-host jobs).
  useEffect(() => {
    const buffer = outputBufferRef.current!;
    if (!visible || !jobID) {
      setOutputLoading(false);
      return;
    }
    const readKey = `${jobID}:${readFrom}:${reloadOutput}`;
    const changedPage = outputReadKeyRef.current !== readKey;
    outputReadKeyRef.current = readKey;
    const snap = useCoreDataStore.getState().snapshot;
    const knownInitial =
      latestJobPropRef.current ??
      snap?.jobs.find((j) => j.job_id === jobID) ??
      snap?.pending_approvals.find((j) => j.job_id === jobID) ??
      (loadedDetailRef.current?.job.job_id === jobID
        ? loadedDetailRef.current.job
        : undefined);
    const startsTerminal = Boolean(
      knownInitial && isTerminalState(knownInitial.state),
    );

    buffer.clear();
    setDetailError("");
    setDetailErrorCode("");
    setOutputHasData(false);
    setOutputTruncated(false);
    setOutputPreparing(false);
    setPageHasMore(false);
    setOutputVersion(buffer.version);
    if (changedPage) {
      setFollowing(!startsTerminal);
      if (!startsTerminal) setFollowTrigger((n) => n + 1);
    }

    setOutputLoading(true);
    let alive = true;
    let cursor = readFrom;
    let historyFetched = false;
    let outputUnavailable = false;
    let drainedTerminal = false;
    const cachedDetail =
      loadedDetailRef.current?.job.job_id === jobID
        ? loadedDetailRef.current
        : null;
    let detailVersion = cachedDetail
      ? `${cachedDetail.job.updated_at}:${cachedDetail.job.state}`
      : "";
    let lastKnownState = knownInitial?.state ?? cachedDetail?.job.state ?? "";
    let wasTerminal = startsTerminal;
    let readFailed = false;
    let lastDetailPollAt = cachedDetail ? performance.now() : 0;
    let lastHistoricalText: string | null = null;
    let pendingChunks: string[] = [];
    let pendingChars = 0;
    let paint: number | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const flush = () => {
      paint = undefined;
      if (!alive || pendingChunks.length === 0) return;
      const batch = pendingChunks;
      pendingChunks = [];
      pendingChars = 0;
      for (const chunk of batch) buffer.append(chunk);
      setOutputHasData(!buffer.isEmpty);
      if (buffer.truncated) setOutputTruncated(true);
      setOutputVersion(buffer.version);
    };
    const append = (text: string) => {
      if (!text) return;
      pendingChunks.push(text);
      pendingChars += text.length;
      if (pendingChars > MAX_OUTPUT_CHARS * 2) {
        const joined = pendingChunks.join("");
        const cut = safeCutForward(joined, joined.length - MAX_OUTPUT_CHARS);
        const trimmed = joined.slice(cut);
        pendingChunks = trimmed ? [trimmed] : [];
        pendingChars = trimmed.length;
        setOutputTruncated(true);
      }
      if (!document.hidden && paint === undefined) {
        paint = requestAnimationFrame(flush);
      }
    };

    const tick = async () => {
      let more = false;
      let isTerm = false;
      let waitingArchive = false;
      try {
        const snapNow = useCoreDataStore.getState().snapshot;
        const known =
          snapNow?.jobs.find((j) => j.job_id === jobID) ??
          snapNow?.pending_approvals.find((j) => j.job_id === jobID) ??
          (latestJobPropRef.current?.job_id === jobID
            ? latestJobPropRef.current
            : undefined);
        const version = known ? `${known.updated_at}:${known.state}` : "";
        let latestState = known?.state ?? lastKnownState;
        const staleOutside =
          !known &&
          !isTerminalState(lastKnownState) &&
          performance.now() - lastDetailPollAt >= 1000;
        if (
          !detailVersion ||
          (version && version !== detailVersion) ||
          staleOutside
        ) {
          const data = await desktopCall("Details", jobID);
          if (!alive) return;
          setDetail(data);
          latestState = data.job.state;
          lastKnownState = data.job.state;
          lastDetailPollAt = performance.now();
          detailVersion = version || `${data.job.updated_at}:${data.job.state}`;
          drainedTerminal = false;
        }
        isTerm = isTerminalState(latestState);
        if (isTerm && !wasTerminal) {
          cursor = readFrom;
          historyFetched = false;
          lastHistoricalText = null;
          setFollowing(false);
        }
        wasTerminal = isTerm;
        setDetailError("");
        setDetailErrorCode("");
        if (!outputUnavailable && !drainedTerminal) {
          const deadline = performance.now() + 12;
          let bytes = 0;
          let pages = 0;
          do {
            const page = await desktopCall(
              "Output",
              jobID,
              historyFetched ? readFrom : cursor,
            );
            if (!alive) return;
            setOutputLog(page.log ?? null);
            setOutputPreparing(Boolean(page.preparing));
            if (typeof page.delivered_through_seq === "number") {
              setDetail((cur) =>
                cur?.job.job_id === jobID &&
                cur.delivered_through_seq !== page.delivered_through_seq
                  ? { ...cur, delivered_through_seq: page.delivered_through_seq }
                  : cur,
              );
            }
            let text = "";
            for (const ev of page.events ?? []) {
              if (ev.decode_error) {
                text += tr(
                  "\n[UTF-8 解码异常；可通过 CLI 读取原始字节]\n",
                  "\n[UTF-8 decode error; use CLI to read raw bytes]\n",
                );
              }
              text += ev.text;
            }
            if (!historyFetched && page.has_more && page.next_after <= cursor) {
              throw new Error(tr("输出分页游标没有前进", "Output pagination cursor did not advance"));
            }
            if (isTerm && page.log) {
              if (text !== lastHistoricalText) {
                lastHistoricalText = text;
                if (paint !== undefined) {
                  cancelAnimationFrame(paint);
                  paint = undefined;
                }
                pendingChunks = [];
                pendingChars = 0;
                buffer.clear();
                if (text) buffer.append(text);
                setOutputHasData(!buffer.isEmpty);
                if (buffer.truncated) setOutputTruncated(true);
                setOutputVersion(buffer.version);
              }
              cursor = page.next_after;
              setPageNext(page.next_after);
              setPageHasMore(page.has_more);
              if (!page.preparing) historyFetched = true;
              waitingArchive =
                page.log.state === "recording" ||
                Boolean(page.log.pending) ||
                Boolean(page.preparing);
              more = false;
            } else {
              cursor = page.next_after;
              if (text) append(text);
              bytes += text.length * 2;
              pages++;
              more = page.has_more;
            }
          } while (
            more &&
            bytes < 512 * 1024 &&
            pages < 16 &&
            performance.now() < deadline
          );
          if (isTerm && !more && !waitingArchive) drainedTerminal = true;
        }
        if (alive) setOutputLoading(false);
      } catch (e) {
        if (!alive) return;
        const failure = e as {
          code?: string;
          details?: { first_available_seq?: number };
        };
        if (
          failure.code === "CURSOR_EXPIRED" &&
          failure.details?.first_available_seq
        ) {
          cursor = failure.details.first_available_seq - 1;
          append(
            tr(
              "\n[输出已超出内存保留窗口，部分内容不可恢复]\n",
              "\n[Output exceeded in-memory retention window; some lines are unrecoverable]\n",
            ),
          );
          more = true;
        } else if (failure.code === "OUTPUT_NOT_RETAINED") {
          outputUnavailable = true;
          setOutputLoading(false);
          append(
            tr(
              "\n[此任务没有可回放的持久化输出]\n",
              "\n[No persisted output is available for this task]\n",
            ),
          );
        } else {
          readFailed = true;
          setOutputLoading(false);
          setDetailError(errorText(e));
          setDetailErrorCode(errorCode(e));
        }
      } finally {
        if (alive && !readFailed) {
          if (document.hidden) flush();
          const delay = document.hidden
            ? 1500
            : more
              ? 0
              : drainedTerminal
                ? 1200
                : 180;
          timer = setTimeout(() => void tick(), delay);
        }
      }
    };
    void tick();
    return () => {
      alive = false;
      clearTimeout(timer);
      if (paint !== undefined) cancelAnimationFrame(paint);
    };
  }, [jobID, visible, readFrom, reloadOutput]);

  const toggleEnv = useCallback((name: string) => {
    setShownEnv((cur) => {
      const next = new Set(cur);
      if (next.has(name)) next.delete(name);
      else next.add(name);
      return next;
    });
  }, []);

  const detailReady = Boolean(
    pendingApproval &&
      detail &&
      detail.job.job_id === jobID &&
      (!currentJob?.execution_digest ||
        detail.job.execution_digest === currentJob.execution_digest),
  );
  const requiresExplicitReview = Boolean(
    host?.production || detail?.secret_review?.new_scope || detail?.execution.sudo_secret ||
      detail?.risks?.some((r) => r.level === "high"),
  );
  const canApproveDirectly =
    detailReady && !detail?.secret_review?.missing?.length && (!detail?.job.file_apply?.project_secret || Boolean(detail.secret_review)) &&
    (!requiresExplicitReview
      ? tab === "script"
      : reviewedScripts.has(`${jobID}:${detail?.job.execution_digest}`));

  const runExecutionAction = async (kind: ExecutionAction, send: () => Promise<unknown>) => {
    const key = `job:${jobID}`;
    if (!jobID || useFeedbackStore.getState().busyKeys.has(key)) return;
    const request = { jobID, kind };
    setExecution(request);
    try {
      await action(key, send);
    } finally {
      // Another job may have been selected and acted on during the refresh.
      setExecution(active => active === request ? null : active);
    }
  };

  const cancelJob = () => runExecutionAction("cancel", () => desktopCall("Cancel", jobID));
  const approve = (allow: boolean) => {
    if (
      !detail ||
      !jobID ||
      isBusy(`job:${jobID}`) ||
      (allow && !canApproveDirectly)
    ) {
      return;
    }
    setReviewedScripts(new Set());
    void runExecutionAction(allow ? "approve" : "reject", async () => {
      await desktopCall("Approve", jobID, detail.job.execution_digest, allow);
      recordApproval(jobSummary(detail.job, hostMap.get(detail.job.host_id)), allow ? "allow" : "reject");
      if (allow && loadedDetailRef.current?.job.job_id === jobID) setTab("output");
      pushToast(
        allow
          ? message("已批准执行任务", "Job approved & running")
          : message("已拒绝该任务", "Job rejected"),
        allow ? "ok" : "warn",
      );
    });
  };

  const runHistoryAction = async (kind: HistoryAction, action: () => Promise<void>) => {
    setHistory(previous => new Map(previous).set(jobID, kind));
    setHistoryError("");
    try {
      await action();
    } catch (err) {
      if (selectedJob.current === jobID) setHistoryError(errorText(err));
      else pushToast(message("任务 {id} 操作失败：{error}", "Job {id} action failed: {error}", { id: jobID, error: errorText(err) }), "warn");
    } finally {
      setHistory(previous => {
        const next = new Map(previous);
        next.delete(jobID);
        return next;
      });
    }
  };

  const mutateHistory = async (purge: boolean) => {
    if (!currentJob || historyBusy) return;
    return runHistoryAction(purge ? "purge" : "archive", async () => {
      await desktopCall("ChangeHistory", currentJob.job_id, !currentJob.archived, purge);
      pushToast(
        purge
          ? message("已永久清理任务记录", "Job record permanently purged")
          : currentJob.archived
            ? message("已取消归档", "Job unarchived")
            : message("已归档任务记录", "Job archived"),
      );
      if (purge) useApprovalHistory.setState(rows => rows.filter(r => r.key !== "job:" + currentJob.job_id), true);
      if (selectedJob.current === jobID) setConfirmPurge(false);
      await onHistoryChanged(jobID, purge);
    });
  };

  const resolveManually = async (noteOverride?: string) => {
    if (!currentJob || historyBusy) return;
    return runHistoryAction(noteOverride === undefined ? "note" : "resolve", async () => {
      const note = (noteOverride !== undefined ? noteOverride : resolveNote).trim();
      const updated = await desktopCall(
        "ResolveUnresolvedJob",
        currentJob.job_id,
        note,
      );
      onJobUpdated(updated);
      setDetail((cur) =>
        cur?.job.job_id === updated.job_id ? { ...cur, job: updated } : cur,
      );
      if (selectedJob.current === jobID) {
        setResolveOpen(false);
        setResolveNote("");
      }
      await onHistoryChanged(jobID, false);
      pushToast(message("已确认远端状态并写入记录", "Remote state verified and recorded"));
    });
  };

  const frozenTarget =
    currentJob?.target_address && currentJob.remote_user
      ? `${currentJob.remote_user}@${currentJob.target_address}:${currentJob.target_port ?? 22}`
      : host
        ? `${host.user}@${host.address}:${host.port}`
        : "—";

  const outputStrip = describeOutputStrip(detail);
  const jobBusy = historyBusy || isBusy(`job:${jobID}`);
  const historyMutable = Boolean(currentJob && canChangeHistory(currentJob));
  const manuallyResolvable = Boolean(currentJob && canResolveManually(currentJob));

  return {
    jobID,
    job,
    host,
    hostLabel,
    visible,
    onOpenHostTerminal,
    hostMap,
    cancelJob,
    executionAction,
    copyText,
    tab,
    setTab,
    wrap,
    setWrap,
    following,
    setFollowing,
    followTrigger,
    setFollowTrigger,
    detailError,
    detailErrorCode,
    outputVersion,
    outputHasData,
    outputTruncated,
    outputLog,
    outputPreparing,
    outputLoading,
    pageHasMore,
    pageNext,
    setPageCursor,
    reloadOutput,
    setReloadOutput,
    readFrom,
    previousPages,
    shownEnv,
    setReviewedScripts,
    outputSearchOpen,
    setOutputSearchOpen,
    resolveOpen,
    setResolveOpen,
    resolveNote,
    setResolveNote,
    confirmPurge,
    setConfirmPurge,
    historyAction,
    historyError,
    outputBufferRef,
    detail,
    currentJob,
    pendingApproval,
    toggleEnv,
    requiresExplicitReview,
    canApproveDirectly,
    approve,
    mutateHistory,
    resolveManually,
    frozenTarget,
    outputStrip,
    jobBusy,
    historyMutable,
    manuallyResolvable,
  };
}
export type JobDetailModel = ReturnType<typeof useJobDetail>;
export type LoadedJobDetail = Omit<JobDetailModel, "detail"> & { detail: Detail };
