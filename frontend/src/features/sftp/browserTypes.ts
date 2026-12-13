import type { SFTPEntry } from "../../api";
export type SortKey = "name" | "size" | "mod_time" | "mode";
export type SortDir = "asc" | "desc";

export type SubModal =
  | null
  | { kind: "mkdir" }
  | { kind: "rename"; entry: SFTPEntry }
  | { kind: "chmod"; entry: SFTPEntry }
  | { kind: "delete"; entry: SFTPEntry }
  | { kind: "open_path" }
  | { kind: "safe_edit"; path: string }
  | { kind: "backups" };
