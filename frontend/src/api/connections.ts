import type { Connection } from "./types/hosts";

function timeValue(ts?: string) {
  if (!ts) return 0;
  const parsed = Date.parse(ts);
  return Number.isNaN(parsed) ? 0 : parsed;
}

export function connectionForHost(connections: Connection[], hostID: string) {
  const matches = connections
    .filter((c) => c.host_id === hostID)
    .sort((a, b) => {
      const diff = timeValue(b.created_at) - timeValue(a.created_at);
      return diff !== 0 ? diff : b.id.localeCompare(a.id);
    });
  return (
    matches.find((c) => c.state === "ready") ??
    matches.find(
      (c) => c.state === "connecting" || c.state === "awaiting_user_action",
    ) ??
    matches[0]
  );
}

export function readyConnectionsForHost(
  connections: Connection[],
  hostID: string,
) {
  return connections
    .filter((c) => c.host_id === hostID && c.state === "ready")
    .sort((a, b) => {
      const diff = timeValue(b.created_at) - timeValue(a.created_at);
      return diff !== 0 ? diff : b.id.localeCompare(a.id);
    });
}
