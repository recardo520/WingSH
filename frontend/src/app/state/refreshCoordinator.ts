import type { core_DesktopChanges } from "../../api/desktopContract";

export type RefreshBatch = Pick<core_DesktopChanges, "domains" | "progress">;

// Undefined means an authoritative read. Only positive invalidations are emitted.
function merge(a?: RefreshBatch, b?: RefreshBatch): RefreshBatch | undefined {
  if (!a || !b) return undefined;
  const domains = { ...a.domains, ...b.domains };
  const progress = domains.jobs ? undefined : { ...a.progress, ...b.progress };
  return { domains, progress };
}

// A mutation needs a read started after its completion. Ordinary readers may
// share the active read; fresh readers share one queued successor instead.
export function createRefreshCoordinator<T>(read: (batch?: RefreshBatch) => Promise<T>) {
  let active: Promise<T> | null = null;
  let queued: {
    batch?: RefreshBatch;
    promise: Promise<T>;
    resolve: (value: T | PromiseLike<T>) => void;
    reject: (reason: unknown) => void;
  } | null = null;

  function start(batch?: RefreshBatch): Promise<T> {
    const request = Promise.resolve().then(() => read(batch));
    active = request;
    const finish = () => {
      if (active !== request) return;
      active = null;
      const next = queued;
      queued = null;
      if (next) void start(next.batch).then(next.resolve, next.reject);
    };
    void request.then(finish, finish);
    return request;
  }

  return {
    refresh(fresh = false, batch?: RefreshBatch): Promise<T> {
      if (!active) return start(batch);
      if (!fresh) return active;
      if (!queued) {
        let resolve!: (value: T | PromiseLike<T>) => void;
        let reject!: (reason: unknown) => void;
        const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
        queued = { promise, resolve, reject, batch };
      } else queued.batch = merge(queued.batch, batch);
      return queued.promise;
    },
  };
}
