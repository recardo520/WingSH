import { create } from "zustand";
import { errorText } from "../../../api";
import { message, backendMessage, type DisplayMessage } from "../../../shared/i18n";
import { type ToastEntry } from "../../../shared/ui/ToastStack";

let toastSeq = 1;
let copyTimer: ReturnType<typeof setTimeout> | undefined;

export interface FeedbackState {
  toasts: ToastEntry[];
  busyKeys: Set<string>;
  copiedKey: string;
  error: DisplayMessage;
  notificationNotice: DisplayMessage;
  notificationError: DisplayMessage;
  notificationsEnabled: boolean;
  dismissedNotice: DisplayMessage;
  nativeLanguageError: string;
  nativeLanguageSyncing: boolean;
  nativeLanguageSyncAttempt: number;
  setNativeLanguageSyncStatus: (pending: boolean, error?: string) => void;
  retryNativeLanguageSync: () => void;
  pushToast: (message: DisplayMessage, tone?: "ok" | "warn" | "error") => void;
  setError: (msg: DisplayMessage) => void;
  setNotificationNotice: (msg: DisplayMessage) => void;
  setNotificationError: (msg: DisplayMessage) => void;
  setNotificationsEnabled: (enabled: boolean) => void;
  dismissNotice: (text: DisplayMessage) => void;
  addBusy: (key: string) => void;
  removeBusy: (key: string) => void;
  copyText: (text: string, label: DisplayMessage, key?: string) => Promise<void>;
  clearTimers: () => void;
}

export const useFeedbackStore = create<FeedbackState>((set, get) => ({
  toasts: [],
  busyKeys: new Set<string>(),
  copiedKey: "",
  error: "",
  notificationNotice: "",
  notificationError: "",
  notificationsEnabled: false,
  dismissedNotice: "",
  nativeLanguageError: "",
  nativeLanguageSyncing: false,
  nativeLanguageSyncAttempt: 0,
  setNativeLanguageSyncStatus: (nativeLanguageSyncing, nativeLanguageError = "") =>
    set({ nativeLanguageSyncing, nativeLanguageError }),
  retryNativeLanguageSync: () =>
    set((s) => ({ nativeLanguageSyncAttempt: s.nativeLanguageSyncAttempt + 1 })),

  pushToast: (message, tone = "ok") => {
    if (get().toasts.some((toast) => toast.tone === tone && JSON.stringify(toast.message) === JSON.stringify(message))) return;
    const id = toastSeq++;
    const durationMs = 2400;
    set((s) => {
      const retained = tone === "ok" ? s.toasts.filter((toast) => toast.tone !== "ok") : s.toasts;
      return { toasts: [...retained.slice(-3), { id, message, tone, durationMs }] };
    });
    setTimeout(() => {
      set((s) => ({ toasts: s.toasts.filter((item) => item.id !== id) }));
    }, durationMs);
  },

  setError: (error) => set((s) => (s.error === error ? s : { error })),
  setNotificationNotice: (notificationNotice) =>
    set((s) => (s.notificationNotice === notificationNotice ? s : { notificationNotice })),
  setNotificationError: (notificationError) =>
    set((s) => (s.notificationError === notificationError ? s : { notificationError })),
  setNotificationsEnabled: (notificationsEnabled) =>
    set((s) => (s.notificationsEnabled === notificationsEnabled ? s : { notificationsEnabled })),
  dismissNotice: (dismissedNotice) =>
    set((s) => (s.dismissedNotice === dismissedNotice ? s : { dismissedNotice })),

  addBusy: (key) =>
    set((s) => {
      if (s.busyKeys.has(key)) return s;
      const next = new Set(s.busyKeys);
      next.add(key);
      return { busyKeys: next };
    }),

  removeBusy: (key) =>
    set((s) => {
      if (!s.busyKeys.has(key)) return s;
      const next = new Set(s.busyKeys);
      next.delete(key);
      return { busyKeys: next };
    }),

  copyText: async (text, label, key = "") => {
    clearTimeout(copyTimer);
    set({ copiedKey: "" });
    if (!navigator.clipboard?.writeText) {
      get().pushToast(message("剪贴板不可用，请检查应用的剪贴板权限。", "Clipboard unavailable. Check the app’s clipboard permissions."), "error");
      return;
    }
    try {
      await navigator.clipboard.writeText(text);
      clearTimeout(copyTimer);
      set({ copiedKey: key || (typeof label === "string" ? label : "clipboard") });
      copyTimer = setTimeout(() => set({ copiedKey: "" }), 1800);
      get().pushToast(label);
    } catch (e) {
      const reason = e instanceof DOMException && e.name === "NotAllowedError"
        ? message("无法复制，请允许应用访问剪贴板。", "Allow clipboard access to copy this content.")
        : message("复制失败：{error}", "Copy failed: {error}", { error: backendMessage(errorText(e)) });
      get().pushToast(reason, "error");
    }
  },

  clearTimers: () => {
    clearTimeout(copyTimer);
  },
}));
