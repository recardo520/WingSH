import { useCallback, useMemo, useState } from "react";
import type { Snapshot } from "../../api";
import type { CoreActionsContextValue, PendingConnectTracker } from "./coreStore";

export function useAuthenticationSelection(snapshot: Snapshot | null,
  pendingConnections: ReadonlyMap<string, PendingConnectTracker>,
  setConnectSession: CoreActionsContextValue["setConnectSession"]) {
  const [preferredChallengeHostID, setPreferredChallengeHostID] = useState("");
  const [preferredTrustHostID, setPreferredTrustHostID] = useState("");

  const activeTrust = useMemo(() => {
    const list = (snapshot?.trust ?? []).filter((t) => {
      const c = snapshot?.connections.find((x) => x.id === t.connection_id);
      return c?.state === "awaiting_user_action";
    });
    if (!list.length) return undefined;
    if (preferredTrustHostID) {
      const match = list.find((t) => {
        const c = snapshot?.connections.find((x) => x.id === t.connection_id);
        return (
          t.host_id === preferredTrustHostID ||
          c?.host_id === preferredTrustHostID
        );
      });
      if (match) return match;
    }
    const tracked = list.find((item) =>
      pendingConnections.has(item.connection_id),
    );
    if (tracked) return tracked;
    return list[0];
  }, [snapshot?.trust, snapshot?.connections, pendingConnections, preferredTrustHostID]);

  const activeChallenge = useMemo(() => {
    const list = snapshot?.authentication ?? [];
    if (!list.length) return undefined;
    if (preferredChallengeHostID) {
      const match = list.find((a) => {
        const c = snapshot?.connections.find((x) => x.id === a.connection_id);
        return (
          a.host_id === preferredChallengeHostID ||
          c?.host_id === preferredChallengeHostID
        );
      });
      if (match) return match;
    }
    const tracked = list.find((item) =>
      pendingConnections.has(item.connection_id),
    );
    if (tracked) return tracked;
    return list[0];
  }, [snapshot?.authentication, snapshot?.connections, pendingConnections, preferredChallengeHostID]);

  const openTrustForHost = useCallback((hostID: string) => {
    setPreferredTrustHostID(hostID);
  }, []);
  const openMfaForHost = useCallback((hostID: string) => {
    setPreferredChallengeHostID(hostID);
    setConnectSession(null);
  }, [setConnectSession]);
  const clearPreferredAuth = useCallback(() => {
    setPreferredTrustHostID("");
    setPreferredChallengeHostID("");
  }, []);

  return { activeTrust, activeChallenge, openTrustForHost, openMfaForHost, clearPreferredAuth };
}
