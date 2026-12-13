import { useEffect, useState } from "react";
import { desktopCall, errorText } from "../../api";
import type { DesktopMethods } from "../../api/desktopContract";

// Poll only visible queries. A failed read remains visible until an explicit retry.
export function useStatusQuery<M extends "Pulse">(method: M, args: DesktopMethods[M]["args"], enabled: boolean, visible: boolean) {
  type T = DesktopMethods[M]["result"];
  const signature = JSON.stringify(args);
  const key = `${method}:${signature}`;
  const [loaded, setLoaded] = useState<{ key: string; data: T } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);
  useEffect(() => {
    let alive = true;
    let running = false;
    let abortRequested = false;
    let request: ReturnType<typeof desktopCall<M>> | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    setError("");
    setBusy(false);
    if (!enabled || !visible) return;
    const run = async () => {
      if (!alive || running || document.hidden) return;
      clearTimeout(timer);
      running = true;
      abortRequested = false;
      setBusy(true);
      setError("");
      let succeeded = false;
      let cancelled = false;
      try {
        request = desktopCall(method, ...args);
        const data = await request;
        if (!alive) return;
        setLoaded({ key, data });
        succeeded = true;
      } catch (err) {
        cancelled = abortRequested;
        if (alive && !cancelled) setError(errorText(err));
      } finally {
        running = false;
        if (alive) {
          setBusy(false);
          if ((succeeded || cancelled) && !document.hidden) {
            timer = setTimeout(() => void run(), cancelled ? 0 : 10_000);
          }
        }
      }
    };
    const visibility = () => {
      clearTimeout(timer);
      if (document.hidden) {
        abortRequested = true;
        void request?.cancel();
      }
      else void run();
    };
    document.addEventListener("visibilitychange", visibility);
    void run();
    return () => {
      alive = false;
      void request?.cancel();
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [method, signature, key, enabled, visible, reload]);
  return { data: loaded?.key === key ? loaded.data : null, busy, error, refresh: () => setReload((n) => n + 1) };
}
