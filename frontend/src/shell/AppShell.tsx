import "./shell.css";
import { DeferredAuthBannerProvider, AddConnectionMenu, HostLibraryTab } from "../features/hosts";
import { HistoryTab, HistoryErrorBoundary } from "../features/jobs";
import { PrivacyCockpit, SecretLockBanner } from "../features/privacy";
import { DiagnosticsPanel } from "../features/settings";
import { KubeDetail, KubeSheet } from "../features/kube";
import { SFTPDropConfirmModal } from "../features/sftp";
import { GuidedTour } from "../features/onboarding";
import { ConnectRequestBanner, TerminalAttachBanner } from "../features/approvals";
import { Button } from "../shared/ui/Controls";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type CSSProperties,
} from "react";
import { isMac, type Host } from "../api";
import { EmptyState } from "../shared/patterns/EmptyState";
import { Icon } from "../shared/ui/Icon";
import { ToastStack } from "../shared/ui/ToastStack";
import { useI18n } from "../shared/i18n";
import type { SettingsTab } from "../app/state/stores/overlayStore";
import {
  useCoreDataStore,
  useFeedbackStore,
  usePreferencesStore,
} from "../app/state/coreStore";
import { useOverlayStore } from "../app/state/stores/overlayStore";
import {
  useActiveSession,
  useMountedSessions,
  useNavigationStore,
  useSessionsStore,
} from "../app/state/tabsStore";
import { lazyView } from "../shared/patterns/lazyView";
import { ActivityRail } from "./ActivityRail";
import { AppGlobalAlerts } from "./AppGlobalAlerts";
import { AppOverlayHost } from "./AppOverlayHost";
import { GlobalTabBar } from "./GlobalTabBar";
import { RightDock } from "./RightDock";
import { SidebarTree } from "./SidebarTree";
import { StatusFooter } from "./StatusFooter";
import { useGlobalShortcuts } from "./useGlobalShortcuts";

const HostSessionView = lazyView(() => import("./HostSessionView").then(m => m.HostSessionView));

function readStoredWidth(
  key: string,
  fallback: number,
  min: number,
  max: number,
) {
  try {
    const raw = Number(localStorage.getItem(key));
    if (Number.isFinite(raw) && raw >= min && raw <= max) return raw;
  } catch {
    // Ignore storage errors in restricted WebViews.
  }
  return fallback;
}

function ToastStackHost() {
  const toasts = useFeedbackStore((s) => s.toasts);
  return <ToastStack items={toasts} />;
}

function CopiedAnnouncer() {
  const copiedKey = useFeedbackStore((s) => s.copiedKey);
  const { t } = useI18n();
  return (
    <span className="sr-only" role="status">
      {copiedKey ? t("已复制到剪贴板", "Copied to clipboard") : ""}
    </span>
  );
}

export function AppShell() {
  const { t } = useI18n();
  const hostMap = useCoreDataStore((s) => s.hostMap);
  const mainView = useNavigationStore((s) => s.mainView);
  const [visitedHistory, setVisitedHistory] = useState(false);
  useEffect(() => {
    if (mainView === "history") setVisitedHistory(true);
  }, [mainView]);
  const clusterTabs = useNavigationStore(s=>s.clusterTabs);
  const clusterId = useNavigationStore(s=>s.clusterId);
  const clusters = useCoreDataStore(s=>s.snapshot?.kube_bindings);
  useEffect(()=>{
    for(const id of clusterTabs){
      if(!clusters?.some(b=>b.id===id)) useNavigationStore.getState().closeCluster(id);
    }
  },[clusters,clusterTabs]);
  const openLibrary = useNavigationStore((s) => s.openLibrary);
  const activeSessionId = useSessionsStore((s) => s.activeSessionId);
  const mountedSessions = useMountedSessions();
  const activeSession = useActiveSession();

  const [sidebarOpen, setSidebarOpen] = useState(
    () => typeof window === "undefined" || window.innerWidth >= 960,
  );
  const [sidebarWidth, setSidebarWidth] = useState(() =>
    readStoredWidth("wingsh.sidebarWidth", 220, 196, 320),
  );
  const [resizingSidebar, setResizingSidebar] = useState(false);
  const sidebarSearchRef = useRef<HTMLInputElement>(null);

  // Auto-collapse sidebar when shrinking below narrow threshold so terminal doesn't become a slit.
  useEffect(() => {
    let wasNarrow = window.innerWidth < 960;
    const onResize = () => {
      const isNarrow = window.innerWidth < 960;
      if (isNarrow && !wasNarrow) {
        setSidebarOpen(false);
      }
      wasNarrow = isNarrow;
    };
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  useGlobalShortcuts({ setSidebarOpen });

  const openSettings = useCallback((tab: SettingsTab = "general") => {
    useOverlayStore.getState().openSettings(tab);
  }, []);

  const openWorkspaces = useCallback(
    (mode: "new" | "edit" = "edit", workspaceId?: string) => {
      useOverlayStore.getState().openWorkspaces(mode, workspaceId);
    },
    [],
  );

  const openPalette = useCallback(() => {
    useOverlayStore.getState().setPaletteOpen(true);
  }, []);

  const [adding, setAdding] = useState<string>();
  const workspaces = useCoreDataStore((s) => s.snapshot?.workspaces);
  function addConnection(workspace: string, kind: "ssh" | "kube") {
    if (kind === "ssh") openAddHostForWorkspace(workspace || undefined);
    else setAdding(workspace);
  }
  const openAddConnection = (kind: "ssh" | "kube") =>
    addConnection(usePreferencesStore.getState().activeWorkspaceId || "", kind);
  const openAddHostForWorkspace = useCallback((workspaceId?: string) => {
    useOverlayStore.getState().openNewHost({ workspaceId });
  }, []);

  const openAddHostInCurrentWorkspace = useCallback(() => {
    const wsId = usePreferencesStore.getState().activeWorkspaceId;
    useOverlayStore.getState().openNewHost({ workspaceId: wsId || undefined });
  }, []);

  const openAddViaJump = useCallback((jump: Host) => {
    useOverlayStore.getState().openNewHost({ defaultJumpHostID: jump.id });
  }, []);

  const openEditHost = useCallback((host: Host) => {
    useOverlayStore.getState().openEditHost(host);
  }, []);

  const openHostInspector = useCallback((host: Host) => {
    const nav = useNavigationStore.getState();
    if (nav.mainView === "library") {
      nav.setSelectedHostForLibrary(host.id);
    } else {
      useSessionsStore.getState().focusSession(host.id);
    }
    nav.setDockMode("inspector");
  }, []);

  const showSidebar = useCallback(() => setSidebarOpen(true), []);
  const toggleSidebar = useCallback(
    () => setSidebarOpen((open) => !open),
    [],
  );

  const startSidebarResize = useCallback(
    (event: React.MouseEvent) => {
      event.preventDefault();
      const startX = event.clientX;
      const startWidth = sidebarWidth;
      const min = 196;
      const max = 320;
      setResizingSidebar(true);
      const onMove = (moveEvent: MouseEvent) => {
        const next = Math.max(
          min,
          Math.min(max, Math.round(startWidth + (moveEvent.clientX - startX))),
        );
        setSidebarWidth(next);
      };
      const onUp = (upEvent: MouseEvent) => {
        const finalWidth = Math.max(
          min,
          Math.min(max, Math.round(startWidth + (upEvent.clientX - startX))),
        );
        try {
          localStorage.setItem("wingsh.sidebarWidth", String(finalWidth));
        } catch {
          // Ignore storage errors.
        }
        setResizingSidebar(false);
        window.removeEventListener("mousemove", onMove);
        window.removeEventListener("mouseup", onUp);
      };
      window.addEventListener("mousemove", onMove);
      window.addEventListener("mouseup", onUp);
    },
    [sidebarWidth],
  );

  return (
    <DeferredAuthBannerProvider>
      <div
        className={`app-window ${isMac ? "is-mac" : ""} ${resizingSidebar ? "is-resizing" : ""}`}
        style={{ "--sb-w": `${sidebarWidth}px` } as CSSProperties}
      >
        <ActivityRail
          sidebarOpen={sidebarOpen}
          onShowSidebar={showSidebar}
          onOpenSettings={openSettings}
        />

        {adding !== undefined && (
          <KubeSheet
            workspaces={workspaces ?? []}
            active={adding}
            close={() => setAdding(undefined)}
          />
        )}
        <SidebarTree
          onAddConnection={addConnection}
          open={sidebarOpen}
          onToggleOpen={toggleSidebar}
          searchRef={sidebarSearchRef}
          onAddViaJump={openAddViaJump}
          onEditHost={openEditHost}
          onOpenHostInspector={openHostInspector}
          onOpenWorkspaces={openWorkspaces}
          onStartResize={startSidebarResize}
          resizing={resizingSidebar}
        />

        <div className="workspace-shell">
          <GlobalTabBar
            sidebarOpen={sidebarOpen}
            onShowSidebar={showSidebar}
            onOpenPalette={openPalette}
            onAddHost={openAddHostInCurrentWorkspace}
          />

          <div className="workspace-alerts">
            <AppGlobalAlerts />
            <SecretLockBanner />
            <ConnectRequestBanner />
            <TerminalAttachBanner />
          </div>

          <div className="stage-row">
            <main className="stage-main" aria-label={t("主工作区", "Main workspace")}>
              {mainView === "session" && !activeSession && (
                <EmptyState
                  icon="terminal"
                  title={t("选择一台主机打开会话", "Select a host to open a session")}
                  action={
                    <>
                      <Button
                        variant="primary"
                        onClick={openLibrary}
                      >
                        <Icon name="grid" className="sm" />
                        <span>{t("打开连接库", "Open Connections")}</span>
                      </Button>
                      <AddConnectionMenu onAdd={openAddConnection}>
                        <Button
                       >
                          <Icon name="plus" className="sm" />
                          <span>{t("添加连接", "Add connection")}</span>
                        </Button>
                      </AddConnectionMenu>
                      <Button
                        onClick={openPalette}
                      >
                        <span>{t("快速切换", "Quick switch")}</span>
                        <kbd>{isMac ? "⌘K" : "Ctrl+Shift+K"}</kbd>
                      </Button>
                    </>
                  }
                >
                  {t(
                    "点击左侧主机开始，或按 {shortcut} 快速切换。",
                    "Select a host in the sidebar to start, or press {shortcut} to switch quickly.",
                    { shortcut: isMac ? "⌘K" : "Ctrl+Shift+K" },
                  )}
                </EmptyState>
              )}

              {/* Keep ALL open & collapsed-with-live-terminals Host Sessions mounted so xterm scrollback & write queues stay intact */}
              {mountedSessions.map((session) => {
                const h = hostMap.get(session.hostId);
                if (!h) return null;
                return (
                  <HostSessionView
                    key={session.id}
                    session={session}
                    host={h}
                    visible={
                      mainView === "session" && activeSessionId === session.id
                    }
                  />
                );
              })}

              {clusters?.filter(b=>clusterTabs.includes(b.id)).map(b=>
                <KubeDetail key={b.id} binding={b} visible={mainView==="cluster"&&clusterId===b.id}/>)}
              <HostLibraryTab
                visible={mainView === "library"}
                onAddConnection={openAddConnection}
                onAddViaJump={openAddViaJump}
                onEditHost={openEditHost}
                onOpenHostInspector={openHostInspector}
                onOpenWorkspaces={openWorkspaces}
                onOpenSettings={openSettings}
              />

              {(visitedHistory || mainView === "history") && (
                <HistoryErrorBoundary visible={mainView === "history"}>
                  <HistoryTab
                    visible={mainView === "history"}
                    onOpenSettings={openSettings}
                  />
                </HistoryErrorBoundary>
              )}
              <PrivacyCockpit visible={mainView === "privacy"} />
              {mainView === "ai-setup" && <DiagnosticsPanel />}
            </main>

            <RightDock />
          </div>

          <StatusFooter />
        </div>

        <ToastStackHost />
        <CopiedAnnouncer />

        <AppOverlayHost
          onToggleSidebar={toggleSidebar}
        />
        <SFTPDropConfirmModal />
        <GuidedTour sidebarOpen={sidebarOpen} setSidebar={setSidebarOpen} />
      </div>
    </DeferredAuthBannerProvider>
  );
}
