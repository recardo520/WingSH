import { useNavigationStore } from "../../app/state/stores/navigationStore";
import { terminal as isTerminalState } from "../../api";
import { useI18n } from "../../shared/i18n";
import { OutputViewer } from "../output/OutputViewer";
import { OutputLogNotice } from "../output/OutputLogNotice";
import { OutputSearchBar } from "./OutputSearchBar";

import type { LoadedJobDetail } from "./useJobDetail";
export function JobOutputPanel({ model }: {
  model: Pick<LoadedJobDetail,
    "copyText"
    | "jobID"
    | "visible"
    | "tab"
    | "setTab"
    | "wrap"
    | "following"
    | "setFollowing"
    | "followTrigger"
    | "outputVersion"
    | "outputHasData"
    | "outputLog"
    | "outputPreparing"
    | "outputLoading"
    | "pageHasMore"
    | "pageNext"
    | "setPageCursor"
    | "reloadOutput"
    | "setReloadOutput"
    | "readFrom"
    | "previousPages"
    | "outputSearchOpen"
    | "setOutputSearchOpen"
    | "outputBufferRef"
    | "currentJob"
    | "pendingApproval"
    | "outputStrip"
  >;
}) {
  const { t } = useI18n();
  const {
    copyText,
    jobID,
    visible,
    tab,
    setTab,
    wrap,
    following,
    setFollowing,
    followTrigger,
    outputVersion,
    outputHasData,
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
    outputSearchOpen,
    setOutputSearchOpen,
    outputBufferRef,
    currentJob,
    pendingApproval,
    outputStrip,
  } = model;
  return (
    <>
      {/* Output Tab */}
      <div
        id="panel-output"
        role="tabpanel"
        aria-labelledby="tab-output"
        className="output-stage"
        hidden={tab !== "output"}
      >
        {(() => {
          const showPaging = Boolean(
            outputLog &&
              isTerminalState(currentJob?.state ?? "") &&
              outputLog.state !== "pruned" &&
              outputLog.state !== "unretained" &&
              (outputLog.last_seq > 0 ||
                outputLog.committed_seq > 0 ||
                outputHasData ||
                readFrom > 0 ||
                pageHasMore),
          );
          if (!outputLog) return null;
          const multiplePages = previousPages.length > 0 || pageHasMore;
          return (
            <div className="output-meta-bar">
              {outputLog && (
                <OutputLogNotice
                  log={outputLog}
                  preparing={outputPreparing}
                  inline
                />
              )}
              {showPaging && (
                <div
                  className="output-history-controls inline"
                  aria-label={t("历史输出分页", "Output history pagination")}
                >
                  <button
                    type="button"
                    className="btn sm"
                    disabled={outputLoading}
                    onClick={() => {
                      setPageCursor({ jobID, start: 0, previous: [] });
                      setReloadOutput((n) => n + 1);
                    }}
                  >
                    {t("从头查看", "Start")}
                  </button>
                  {multiplePages && <>
                    <button
                      type="button"
                      className="btn sm"
                      disabled={outputLoading || previousPages.length === 0}
                      onClick={() => {
                        setPageCursor({
                          jobID,
                          start: previousPages[previousPages.length - 1],
                          previous: previousPages.slice(0, -1),
                        });
                      }}
                    >
                      {t("上一页", "Previous")}
                    </button>
                    <span className="muted num">
                      {t("第 {page} 页", "Page {page}", { page: previousPages.length + 1 })}
                    </span>
                    <button
                      type="button"
                      className="btn sm"
                      disabled={
                        outputLoading || !pageHasMore || outputPreparing
                      }
                      onClick={() => {
                        setPageCursor({
                          jobID,
                          start: pageNext,
                          previous: [...previousPages, readFrom],
                        });
                      }}
                    >
                      {t("下一页", "Next")}
                    </button>
                  </>}
                </div>
              )}
            </div>
          );
        })()}
        {!pendingApproval && outputStrip && (
          <div className="output-script-strip">
            <span className="muted">{outputStrip.label}</span>
            <code title={outputStrip.text}>{outputStrip.text}</code>
            <button
              type="button"
              className="link-btn subtle"
              onClick={() => setTab("script")}
            >
              {outputStrip.action}
            </button>
          </div>
        )}
        <OutputSearchBar
          jobID={jobID}
          open={outputSearchOpen}
          onClose={() => setOutputSearchOpen(false)}
          onJumpToSeq={(seq) => {
            setPageCursor({
              jobID,
              start: seq,
              previous: [...previousPages, readFrom],
            });
          }}
        />
        <OutputViewer
          onCopySelection={(text) => void copyText(text, t("已复制选中内容", "Selection copied"))}
          onInspectAlias={currentJob ? (alias) => useNavigationStore.getState().openPrivacyMapping(alias, currentJob.host_id, { jobId: jobID }) : undefined}
          buffer={outputBufferRef.current!}
          version={outputVersion}
          jobKey={`${jobID}:${readFrom}:${reloadOutput}`}
          wrap={wrap}
          following={following}
          followTrigger={followTrigger}
          onFollowingChange={setFollowing}
          visible={visible && tab === "output"}
          sourceVisible={visible}
          loading={outputLoading}
          emptyMessage={
            outputLoading
              ? t("正在读取输出…", "Loading output...")
              : pendingApproval
                ? t("等待批准，尚未执行脚本。", "Pending approval; script has not run yet.")
                : isTerminalState(currentJob?.state ?? "")
                  ? outputLog?.saved_bytes && outputLog.state === "complete"
                    ? t("当前页没有可显示的内容。", "No content to display on this page.")
                    : t("此任务没有可用的输出。", "No output available for this job.")
                  : t("等待远端输出…", "Waiting for remote output...")
          }
        />
      </div>

    </>
  );
}
