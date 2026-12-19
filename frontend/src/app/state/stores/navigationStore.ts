import { create } from "zustand";
import { useCoreDataStore } from "./coreDataStore";
import { usePreferencesStore } from "./preferencesStore";

export type MainView = "cluster" | "session" | "library" | "history" | "privacy" | "ai-setup";
export type PrivacySubtab = "stats" | "mappings" | "rules" | "secrets";
export type DockMode = null | "inspector" | "approvals";

export interface TaskCenterTarget {
  hostId: string;
  jobId: string;
  returnHostId: string;
  nonce: number;
}

let privacyNavigator: ((next: PrivacySubtab) => void) | null = null;
let closeConfirmationReset: (() => void) | null = null;
let taskTargetSeq = 1;

export function registerPrivacyNavigator(
  fn: ((next: PrivacySubtab) => void) | null,
): void {
  privacyNavigator = fn;
}

export function registerCloseConfirmationReset(fn: () => void): void {
  closeConfirmationReset = fn;
}

// Store UI locations only; credentials, output, aliases and grants stay in their existing owners.
function readLocation(): Partial<Pick<NavigationState, "mainView" | "privacySubtab" | "selectedHostForLibrary" | "selectedTaskJobId">> {
  try {
    const value = JSON.parse(localStorage.getItem("wingsh.location") || "null");
    if (!value || typeof value !== "object") return {};
    return {
      mainView: ["session", "library", "history", "privacy", "ai-setup"].includes(value.mainView) ? value.mainView : "library",
      privacySubtab: ["stats", "mappings", "rules", "secrets"].includes(value.privacySubtab) ? value.privacySubtab : "stats",
      selectedHostForLibrary: typeof value.selectedHostForLibrary === "string" ? value.selectedHostForLibrary : "",
      selectedTaskJobId: typeof value.selectedTaskJobId === "string" ? value.selectedTaskJobId : "",
    };
  } catch {
    return {}; // A storage failure only disables restoring the UI location.
  }
}

/** Keep targeted host navigation inside an accurate desktop browsing scope. */
export function browseHost(hostId: string): void {
  const preferences = usePreferencesStore.getState();
  const workspaces = useCoreDataStore.getState().snapshot?.workspaces;
  if (!hostId || !preferences.activeWorkspaceId || !workspaces) return;
  if (workspaces.find((w) => w.id === preferences.activeWorkspaceId)?.host_ids.includes(hostId)) return;
  preferences.setActiveWorkspaceId(workspaces.find((w) => w.host_ids.includes(hostId))?.id ?? "");
}

export interface NavigationState {
  privacyReturnSource: { hostId: string; jobId: string; terminalId: string } | null;
  openJobPrivacy: (hostId: string, jobId: string) => void;
  mappingTarget: { alias: string; hostId: string; nonce: number } | null;
  openPrivacyMapping: (alias: string, hostId: string, source?: { jobId?: string; terminalId?: string }) => void;
  mainView: MainView;
  clusterTabs: string[];
  clusterId: string;
  openCluster: (id:string) => void;
  closeCluster: (id:string) => void;
  privacySubtab: PrivacySubtab;
  dockMode: DockMode;
  approvalKey: string;
  openApproval: (key: string) => void;
  closeApproval: () => void;
  selectedHostForLibrary: string;
  taskTarget: TaskCenterTarget | null;
  selectedTaskJobId: string;

  setMainView: (view: MainView) => void;
  setPrivacySubtab: (subtab: PrivacySubtab) => void;
  setDockMode: (mode: DockMode) => void;
  toggleDock: (mode: "inspector" | "approvals") => void;
  setSelectedHostForLibrary: (hostId: string) => void;
  setSelectedTaskJobId: (jobId: string) => void;
  clearTaskReturnHost: () => void;

  openWorkspace: () => void;
  openLibrary: () => void;
  openHistory: () => void;
  openAISetup: () => void;
  openHostTasks: (
    hostId: string,
    jobId?: string,
    opts?: { returnHostId?: string },
  ) => void;
  openPrivacy: (subtab?: PrivacySubtab) => void;
}

export const useNavigationStore = create<NavigationState>((set) => ({
  privacyReturnSource: null,
  openJobPrivacy: (hostId, jobId) => {
    set({ privacyReturnSource: { hostId, jobId, terminalId: "" } });
    useNavigationStore.getState().openPrivacy("rules");
  },
  mappingTarget: null,
  openPrivacyMapping: (alias, hostId, source) => {
    set({
      privacyReturnSource: source ? { hostId, jobId: source.jobId ?? "", terminalId: source.terminalId ?? "" } : null,
      mappingTarget: { alias, hostId, nonce: ++taskTargetSeq },
    });
    useNavigationStore.getState().openPrivacy("mappings");
  },
  mainView: "library",
  privacySubtab: "stats",
  dockMode: null,
  approvalKey: "",
  openApproval: (approvalKey) => set({ dockMode: "approvals", approvalKey }),
  closeApproval: () => set({ approvalKey: "" }),
  selectedHostForLibrary: "",
  taskTarget: null,
  selectedTaskJobId: "",
  ...readLocation(),
  clusterTabs: [],
  clusterId: "",
  openCluster: (id) => {
    closeConfirmationReset?.();
    const b = useCoreDataStore.getState().snapshot?.kube_bindings?.find(row=>row.id===id);
    if (!b) return;
    const prefs = usePreferencesStore.getState();
    if (prefs.activeWorkspaceId && prefs.activeWorkspaceId !== b.workspace_id) prefs.setActiveWorkspaceId(b.workspace_id);
    set(s=>({
      mainView:"cluster", clusterId:id,
      clusterTabs:s.clusterTabs.includes(id)?s.clusterTabs:[...s.clusterTabs,id],
      dockMode:s.dockMode==="inspector"?null:s.dockMode,
    }));
  },
  closeCluster: (id) => set(s=>{
    const clusterTabs=s.clusterTabs.filter(tab=>tab!==id);
    const clusterId=s.clusterId===id?clusterTabs.at(-1)??"":s.clusterId;
    return {clusterTabs,clusterId,mainView:s.mainView==="cluster"&&!clusterId?"library":s.mainView};
  }),

  setMainView: (view) =>
    set((s) => (s.mainView === view ? s : { mainView: view })),

  setPrivacySubtab: (subtab) =>
    set((s) => (s.privacySubtab === subtab ? s : { privacySubtab: subtab })),

  setDockMode: (mode) =>
    set((s) => (s.dockMode === mode ? s : { dockMode: mode, approvalKey: "" })),

  toggleDock: (mode) =>
    set((s) => ({ dockMode: s.dockMode === mode ? null : mode, approvalKey: "" })),

  setSelectedHostForLibrary: (hostId) =>
    set((s) =>
      s.selectedHostForLibrary === hostId
        ? s
        : { selectedHostForLibrary: hostId },
    ),

  setSelectedTaskJobId: (jobId) =>
    set((s) =>
      s.selectedTaskJobId === jobId ? s : { selectedTaskJobId: jobId },
    ),

  clearTaskReturnHost: () =>
    set((s) =>
      s.taskTarget?.returnHostId
        ? { taskTarget: { ...s.taskTarget, returnHostId: "" } }
        : s,
    ),

  openWorkspace: () => {
    closeConfirmationReset?.();
    set((s) => (s.mainView === "session" ? s : { mainView: "session" }));
  },

  openLibrary: () => {
    closeConfirmationReset?.();
    set((s) => (s.mainView === "library" ? s : { mainView: "library" }));
  },

  openAISetup: () => {
    closeConfirmationReset?.();
    set((s) => (s.mainView === "ai-setup" ? s : { mainView: "ai-setup" }));
  },

  openHistory: () => {
    closeConfirmationReset?.();
    set((s) => ({
      mainView: "history",
      taskTarget: s.taskTarget?.returnHostId
        ? { ...s.taskTarget, returnHostId: "" }
        : s.taskTarget,
    }));
  },

  openHostTasks: (hostId, jobId, opts) => {
    closeConfirmationReset?.();
    browseHost(hostId);
    const nonce = ++taskTargetSeq;
    set((s) => ({
      mainView: "history",
      selectedHostForLibrary: hostId || s.selectedHostForLibrary,
      selectedTaskJobId: jobId ?? s.selectedTaskJobId,
      taskTarget: {
        hostId,
        jobId: jobId ?? "",
        returnHostId: opts?.returnHostId ?? "",
        nonce,
      },
    }));
  },

  openPrivacy: (subtab) => {
    closeConfirmationReset?.();
    if (subtab) {
      if (privacyNavigator) {
        privacyNavigator(subtab);
      } else {
        set((s) =>
          s.privacySubtab === subtab ? s : { privacySubtab: subtab },
        );
      }
    }
    set((s) => (s.mainView === "privacy" ? s : { mainView: "privacy" }));
  },
}));

let savedLocation = "";
useNavigationStore.subscribe((state) => {
  const value = JSON.stringify({
    mainView: state.mainView,
    privacySubtab: state.privacySubtab,
    selectedHostForLibrary: state.selectedHostForLibrary,
    selectedTaskJobId: state.selectedTaskJobId,
  });
  if (value === savedLocation) return;
  savedLocation = value;
  try { localStorage.setItem("wingsh.location", value); } catch {
    // Browsing remains available when WebView storage is unavailable.
  }
});
