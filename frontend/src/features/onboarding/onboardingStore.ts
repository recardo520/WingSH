import { create } from "zustand";
import { desktopCall, errorText } from "../../api";
import type { DesktopMethods } from "../../api/desktopContract";
import type { TourKind } from "./content";

type Status = DesktopMethods["GetOnboardingStatus"]["result"];
export type TourRequest = { kind: TourKind; automatic: boolean };
interface OnboardingState {
  status: Status | null;
  initialized: boolean;
  loading: boolean;
  error: string;
  persistenceError: string;
  request: TourRequest | null;
  marking: boolean;
  presented: boolean;
  initialize: () => Promise<void>;
  open: (kind: TourKind) => void;
  close: () => void;
  markPresented: () => Promise<void>;
}

export const useOnboardingStore = create<OnboardingState>((set, get) => ({
  status: null, initialized: false, loading: false, error: "", persistenceError: "", request: null, marking: false, presented: false,
  initialize: async () => {
    if (get().initialized || get().loading) return;
    set({ loading: true, error: "" });
    try {
      const status = await desktopCall("GetOnboardingStatus");
      set(s => ({ status, request: s.request ?? (status.automatic && !status.seen && !s.presented ? { kind: status.first_use ? "intro" : "release", automatic: true } : null) }));
      if (get().presented) void get().markPresented();
    } catch (error) {
      // A preferences failure must not block SSH use or invent a 'seen' record.
      set({ error: errorText(error) });
    } finally {
      set({ initialized: true, loading: false });
    }
  },
  open: kind => set({ request: { kind, automatic: false }, persistenceError: "" }),
  close: () => set({ request: null }),
  markPresented: async () => {
    set({ presented: true });
    const { status, marking } = get();
    if (!status || status.seen || marking) return;
    set({ marking: true, persistenceError: "" });
    try {
      await desktopCall("MarkOnboardingSeen", status.version);
      set(s => ({ status: s.status ? { ...s.status, seen: true, first_use: false } : null }));
    } catch (error) {
      set({ persistenceError: errorText(error) });
    } finally {
      set({ marking: false });
    }
  },
}));
