import { create } from "zustand";
import type { TerminalView } from "../../../api";
import { tr } from "../../../shared/i18n";

export const TERMINAL_NAMES_KEY = "wingsh.terminalNames";
export const MAX_TERMINAL_NAME_LEN = 40;

export function sanitizeTerminalName(raw: string): string {
  return raw.replace(/[\r\n\t]+/g, " ").trim().slice(0, MAX_TERMINAL_NAME_LEN);
}

function readStoredTerminalNames(): Record<string, string> {
  try {
    const raw = localStorage.getItem(TERMINAL_NAMES_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const out: Record<string, string> = {};
    for (const [id, val] of Object.entries(parsed)) {
      if (typeof val !== "string") continue;
      const clean = sanitizeTerminalName(val);
      if (clean) out[id] = clean;
    }
    return out;
  } catch {
    return {};
  }
}

function writeStoredTerminalNames(names: Record<string, string>) {
  try {
    if (Object.keys(names).length === 0) {
      localStorage.removeItem(TERMINAL_NAMES_KEY);
    } else {
      localStorage.setItem(TERMINAL_NAMES_KEY, JSON.stringify(names));
    }
  } catch {
    // Ignore storage errors in restricted WebViews.
  }
}

export function formatTerminalLabel(t: TerminalView, customName?: string): string {
  const num = t.number ?? 0;
  if (customName) return num > 0 ? `${customName} #${num}` : customName;
  return t.created_by_ai
    ? tr("AI 终端 #{num}", "AI Terminal #{num}", { num })
    : tr("终端 #{num}", "Terminal #{num}", { num });
}

export interface TerminalNamesState {
  names: Record<string, string>;
  setTerminalName: (terminalId: string, raw: string) => void;
  pruneTerminalNames: (validIds: ReadonlySet<string>) => void;
}

export const useTerminalNamesStore = create<TerminalNamesState>((set) => ({
  names: readStoredTerminalNames(),

  setTerminalName: (terminalId, raw) => {
    const clean = sanitizeTerminalName(raw);
    set((prev) => {
      const current = prev.names[terminalId] ?? "";
      if (current === clean) return prev;
      const next = { ...prev.names };
      if (clean) next[terminalId] = clean;
      else delete next[terminalId];
      writeStoredTerminalNames(next);
      return { names: next };
    });
  },

  pruneTerminalNames: (validIds) =>
    set((prev) => {
      let changed = false;
      const next: Record<string, string> = {};
      for (const [id, name] of Object.entries(prev.names)) {
        if (validIds.has(id)) next[id] = name;
        else changed = true;
      }
      if (!changed) return prev;
      writeStoredTerminalNames(next);
      return { names: next };
    }),
}));
