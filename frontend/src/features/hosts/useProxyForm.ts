import { useEffect, useState } from "react";
import { desktopCall, errorText, type Host, type HostInput } from "../../api";
import type { core_ProxyReview } from "../../api/desktopContract";

export function useProxyForm(initial: Host | undefined, address: string, port: string, user: string) {
  const [draft, setDraft] = useState<NonNullable<HostInput["proxy"]>>({ command: "" });
  const [review, setReview] = useState<core_ProxyReview>();
  const [pending, setPending] = useState<"load" | "inspect" | null>(initial?.proxy_version ? "load" : null);
  const [error, setError] = useState("");
  const endpoint = JSON.stringify([address.trim(), Number(port) || 22, user.trim()]);
  const [reviewedEndpoint, setReviewedEndpoint] = useState(endpoint);

  useEffect(() => {
    if (!initial?.proxy_version) return;
    let disposed = false;
    desktopCall("EditProxy", initial.id, initial.proxy_version)
      .then(value => { if (!disposed) setDraft(value); })
      .catch(err => { if (!disposed) setError(errorText(err)); })
      .finally(() => { if (!disposed) setPending(null); });
    return () => { disposed = true; };
  }, [initial?.id, initial?.proxy_version]);

  const current = reviewedEndpoint === endpoint;
  const input = current ? draft : { command: draft.command, alias: draft.alias };
  function change(values: Partial<typeof draft>) {
    setReview(undefined);
    setError("");
    setDraft({ command: draft.command, alias: draft.alias, ...values });
  }

  async function inspect() {
    setPending("inspect");
    setError("");
    setReview(undefined);
    try {
      const result = await desktopCall("InspectProxy", input, address.trim(), Number(port) || 22, user.trim());
      setReview(result);
      setReviewedEndpoint(endpoint);
      setDraft({ ...input, review: result.digest, trust: Boolean(input.trust && result.digest === input.review) });
    } catch (err) {
      change({});
      setError(errorText(err));
    } finally {
      setPending(null);
    }
  }

  return {
    input, loading: pending !== null, inspecting: pending === "inspect", error, change, inspect, targetChanged: Boolean(review && !current), review: current ? review : undefined,
    setTrusted: (trust: boolean) => setDraft({ ...input, trust }),
  };
}
