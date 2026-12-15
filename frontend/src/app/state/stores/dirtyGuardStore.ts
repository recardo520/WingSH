import { useLayoutEffect, useRef } from "react";
import { create } from "zustand";

export interface DirtyGuardState {
  dirty: boolean;
  busy: boolean;
  discard?: () => void;
}

export interface DirtyGuardStatus {
  dirty: boolean;
  busy: boolean;
}

interface DirtyGuardEntry extends DirtyGuardState {
  id: string;
  scope: string;
}

const registry = new Map<string, DirtyGuardEntry>();

// Guided navigation must never bypass a live editor or an in-flight form.
export function hasActiveDirtyGuards(): boolean {
  return [...registry.values()].some(entry => entry.dirty || entry.busy);
}

function registryKey(scope: string, id: string): string {
  return `${scope}\0${id}`;
}

function computeScopeBusy(scope: string): boolean {
  for (const entry of registry.values()) {
    if (entry.scope === scope && entry.busy) return true;
  }
  return false;
}

interface DirtyGuardStoreState {
  busyScopes: Set<string>;
  syncScopeBusy: (scope: string) => void;
}

const useDirtyGuardStore = create<DirtyGuardStoreState>((set) => ({
  busyScopes: new Set<string>(),
  syncScopeBusy: (scope) => {
    const busy = computeScopeBusy(scope);
    set((s) => {
      const had = s.busyScopes.has(scope);
      if (had === busy) return s;
      const next = new Set(s.busyScopes);
      if (busy) next.add(scope);
      else next.delete(scope);
      return { busyScopes: next };
    });
  },
}));

function registerEntry(entry: DirtyGuardEntry): void {
  registry.set(registryKey(entry.scope, entry.id), entry);
}

function unregisterEntry(entry: DirtyGuardEntry): void {
  const key = registryKey(entry.scope, entry.id);
  if (registry.get(key) === entry) {
    registry.delete(key);
  }
}

/**
 * Synchronously inspect all active dirty guards registered under `scope`.
 * Reads the live render-time guard state immediately.
 */
export function getScopeGuardStatus(scope: string): DirtyGuardStatus {
  let dirty = false;
  let busy = false;
  for (const entry of registry.values()) {
    if (entry.scope !== scope) continue;
    if (entry.dirty) dirty = true;
    if (entry.busy) busy = true;
    if (dirty && busy) break;
  }
  return { dirty, busy };
}

/**
 * Invoke every `discard()` callback registered under `scope` and clear dirty
 * flags synchronously so an immediate follow-up close check sees a clean state.
 */
export function discardScopeGuards(scope: string): void {
  for (const entry of registry.values()) {
    if (entry.scope !== scope) continue;
    entry.discard?.();
    entry.dirty = false;
  }
}

/**
 * Synchronously clear dirty/busy flags on entries under `scope` (used when a
 * container confirms discarding edits and is about to unmount the child tab).
 */
export function clearScopeGuards(scope: string): void {
  for (const entry of registry.values()) {
    if (entry.scope !== scope) continue;
    entry.dirty = false;
    entry.busy = false;
  }
  useDirtyGuardStore.getState().syncScopeBusy(scope);
}

/**
 * Reactive selector for UI controls that disable themselves while any guard in
 * `scope` is busy (e.g. a modal footer Close button).
 */
export function useScopeBusy(scope: string): boolean {
  return useDirtyGuardStore((s) => s.busyScopes.has(scope));
}

/**
 * Register a form or editor under `(scope, id)` with the unified dirty guard
 * registry. Updates dirty/busy synchronously during render so Escape, close,
 * and tab-switch handlers read live state immediately; reactive busy-store
 * notifications flush in useLayoutEffect.
 */
export function useDirtyGuard(
  id: string,
  scope: string,
  state: DirtyGuardState,
): void {
  const entryRef = useRef<DirtyGuardEntry | null>(null);
  let entry = entryRef.current;

  if (!entry || entry.id !== id || entry.scope !== scope) {
    if (entry) unregisterEntry(entry);
    entry = {
      id,
      scope,
      dirty: state.dirty,
      busy: state.busy,
      discard: state.discard,
    };
    entryRef.current = entry;
  } else {
    entry.dirty = state.dirty;
    entry.busy = state.busy;
    entry.discard = state.discard;
  }

  registerEntry(entry);

  useLayoutEffect(() => {
    const entry = entryRef.current!;
    registerEntry(entry);
    useDirtyGuardStore.getState().syncScopeBusy(scope);
    return () => {
      unregisterEntry(entry);
      useDirtyGuardStore.getState().syncScopeBusy(scope);
    };
  }, [id, scope]);

  useLayoutEffect(() => {
    useDirtyGuardStore.getState().syncScopeBusy(scope);
  }, [scope, state.busy]);
}
