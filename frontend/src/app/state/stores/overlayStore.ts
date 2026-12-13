import { create } from "zustand";
import type { Host } from "../../../api";
import type { SettingsTab } from "../../../features/settings/SettingsSheet";

export type HostFormState =
  | { mode: "new"; defaultJumpHostID?: string; workspaceId?: string }
  | { mode: "edit"; host: Host };

export interface WorkspaceSheetState {
  mode: "new" | "edit";
  workspaceId?: string;
}

export interface OverlayState {
  paletteOpen: boolean;
  hostForm: HostFormState | null;
  workspaceSheet: WorkspaceSheetState | null;
  settingsTab: SettingsTab | null;
  preferredApprovalJobId: string;
  newTabSignal: number;
  filterOpenSignal: number;

  setPaletteOpen: (next: boolean | ((open: boolean) => boolean)) => void;
  setHostForm: (next: HostFormState | null) => void;
  openNewHost: (opts?: { defaultJumpHostID?: string; workspaceId?: string }) => void;
  openEditHost: (host: Host) => void;
  openWorkspaces: (mode?: "new" | "edit", workspaceId?: string) => void;
  closeWorkspaces: () => void;
  openSettings: (tab?: SettingsTab) => void;
  closeSettings: () => void;
  setPreferredApprovalJobId: (jobId: string) => void;
  triggerNewTab: () => void;
  triggerFilterOpen: () => void;
  dismissQuickBlockingOverlays: () => void;
}

export const selectHasBlockingModal = (s: OverlayState): boolean =>
  Boolean(
    s.hostForm ||
      s.settingsTab ||
      s.workspaceSheet ||
      s.paletteOpen,
  );

export const selectCanQuickDismissBlocking = (s: OverlayState): boolean =>
  s.paletteOpen &&
  !s.hostForm &&
  !s.settingsTab &&
  !s.workspaceSheet;

export const useOverlayStore = create<OverlayState>((set) => ({
  paletteOpen: false,
  hostForm: null,
  workspaceSheet: null,
  settingsTab: null,
  preferredApprovalJobId: "",
  newTabSignal: 0,
  filterOpenSignal: 0,

  setPaletteOpen: (next) =>
    set((s) => {
      const resolved = typeof next === "function" ? next(s.paletteOpen) : next;
      return resolved === s.paletteOpen ? s : { paletteOpen: resolved };
    }),

  setHostForm: (next) =>
    set((s) => (s.hostForm === next ? s : { hostForm: next })),

  openNewHost: (opts) =>
    set({
      hostForm: {
        mode: "new",
        defaultJumpHostID: opts?.defaultJumpHostID,
        workspaceId: opts?.workspaceId,
      },
    }),

  openEditHost: (host) => set({ hostForm: { mode: "edit", host } }),

  openWorkspaces: (mode = "edit", workspaceId) =>
    set({ workspaceSheet: { mode, workspaceId } }),

  closeWorkspaces: () =>
    set((s) => (s.workspaceSheet === null ? s : { workspaceSheet: null })),

  openSettings: (tab = "general") =>
    set((s) => (s.settingsTab === tab ? s : { settingsTab: tab })),

  closeSettings: () =>
    set((s) => (s.settingsTab === null ? s : { settingsTab: null })),

  setPreferredApprovalJobId: (jobId) =>
    set((s) =>
      s.preferredApprovalJobId === jobId ? s : { preferredApprovalJobId: jobId },
    ),

  triggerNewTab: () => set((s) => ({ newTabSignal: s.newTabSignal + 1 })),

  triggerFilterOpen: () =>
    set((s) => ({ filterOpenSignal: s.filterOpenSignal + 1 })),

  dismissQuickBlockingOverlays: () =>
    set((s) => (!s.paletteOpen ? s : { paletteOpen: false })),
}));
