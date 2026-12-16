import { useEffect } from "react";
import { create } from "zustand";
import { desktopCall, errorText, subscribeUpdateProgress } from "../../../api";
import type { desktop_UpdateInfo } from "../../../api/desktopContract";

const day = 24 * 60 * 60 * 1000;
const key = "wingsh.updates.";

type Preferences = {
  auto: boolean;
  attempted: number;
  checked: number;
  skipped: string;
  later: string;
  until: number;
};

interface UpdateState extends Preferences {
  current: string;
  repo: string;
  info: desktop_UpdateInfo | null;
  busy: "" | "check" | "download" | "install";
  error: string;
  storageError: boolean;
  selected: string;
  bytes: number;
  cancel?: () => void;
  initialize: (current: string, repo: string) => void;
  save: (changes: Partial<Preferences>) => void;
  check: (cached?: boolean) => Promise<void>;
  select: (name: string) => void;
  download: () => Promise<void>;
  install: () => Promise<void>;
}

const defaults: Preferences = { auto: true, attempted: 0, checked: 0, skipped: "", later: "", until: 0 };

// Persist scheduling preferences only. Even on restart, release details and
// permission to install must come from the native signature verifier.
export const useUpdateStore = create<UpdateState>((set, get) => ({
  ...defaults,
  current: "",
  repo: "",
  info: null,
  busy: "",
  error: "",
  storageError: false,
  selected: "",
  bytes: 0,
  initialize: (current, repo) => {
    if (get().current) return;
    set({ current, repo });
    if (!repo) return;
    try {
      const raw = localStorage.getItem(key + repo);
      if (raw) {
        const prefs: Preferences = JSON.parse(raw);
        const { auto, attempted, checked, skipped, later, until } = prefs;
        if (
          typeof auto !== "boolean" ||
          typeof skipped !== "string" ||
          typeof later !== "string" ||
          ![attempted, checked, until].every((n) => Number.isSafeInteger(n) && n >= 0)
        )
          throw Error("Invalid update preferences");
        const now = Date.now();
        set({
          auto,
          attempted: attempted > now ? 0 : attempted,
          checked: checked > now ? 0 : checked,
          skipped,
          later,
          until: Math.min(until, now + day),
        });
      }
    } catch {
      set({ storageError: true, auto: false });
    }
    const { auto, attempted, checked } = get();
    if (checked && (!auto || attempted + day > Date.now())) void get().check(true);
  },
  save: (changes) => {
    set(changes);
    const { repo, auto, attempted, checked, skipped, later, until } = get();
    try {
      localStorage.setItem(key + repo, JSON.stringify({ auto, attempted, checked, skipped, later, until }));
      set({ storageError: false });
    } catch {
      set({ storageError: true });
    }
  },
  check: async (cached = false) => {
    if (get().busy || !get().repo) return;
    set({ busy: "check", error: "" });
    if (!cached) get().save({ attempted: Date.now() });
    try {
      const info = await desktopCall("CheckForUpdate", cached);
      set({ info, selected: info.ready || info.packages?.[0]?.name || "" });
      if (!cached) get().save({ checked: get().attempted });
    } catch (e) {
      set({ error: errorText(e), info: null, selected: "" });
    } finally {
      set({ busy: "" });
    }
  },
  select: (selected) => set({ selected, error: "" }),
  download: async () => {
    const { busy, selected, info } = get();
    if (busy || !info || !selected) return;
    set({ busy: "download", bytes: 0, error: "" });
    let unsubscribe: (() => void) | undefined;
    let cancelled = false;
    try {
      unsubscribe = subscribeUpdateProgress((bytes) => set({ bytes }));
      const request = desktopCall("DownloadUpdate", selected);
      set({
        cancel: () => {
          cancelled = true;
          void request.cancel();
        },
      });
      await request;
      set({ info: { ...info, ready: selected, damaged: false } });
      get().save({ skipped: "", later: "", until: 0 });
    } catch (e) {
      set({ error: cancelled ? "UPDATE_CANCELLED" : errorText(e) });
    } finally {
      unsubscribe?.();
      set({ busy: "", cancel: undefined });
    }
  },
  install: async () => {
    const { busy, info, selected } = get();
    if (busy || !selected || selected !== info?.ready) return;
    set({ busy: "install", error: "" });
    try {
      await desktopCall("InstallUpdate", selected);
    } catch (e) {
      const error = errorText(e);
      if (error === "UPDATE_INVALID" || error === "UPDATE_STALE") {
        set({ error, info: { ...info, ready: "", damaged: error === "UPDATE_INVALID" } });
      } else {
        set({ error });
      }
    } finally {
      set({ busy: "" });
    }
  },
}));

export function showUpdate(s: UpdateState) {
  return !!s.info?.packages?.length && s.skipped !== s.info.version && s.later !== s.info.version;
}

export function useUpdateSchedule() {
  const auto = useUpdateStore((s) => s.auto && !!s.repo);
  const attempted = useUpdateStore((s) => s.attempted);
  const busy = useUpdateStore((s) => s.busy);
  const until = useUpdateStore((s) => s.until);
  useEffect(() => {
    if (!auto || busy) return;
    const timer = window.setTimeout(() => void useUpdateStore.getState().check(), Math.max(0, attempted + day - Date.now()));
    return () => clearTimeout(timer);
  }, [auto, attempted, busy]);
  useEffect(() => {
    if (!until) return;
    const timer = window.setTimeout(
      () => useUpdateStore.getState().save({ later: "", until: 0 }),
      Math.max(0, until - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [until]);
}
