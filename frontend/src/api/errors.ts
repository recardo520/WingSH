export function errorCode(error: unknown): string {
  if (typeof error === "object" && error !== null) {
    const e = error as { code?: unknown };
    if (typeof e.code === "string") return e.code;
  }
  return "";
}

export function errorText(error: unknown): string {
  if (typeof error === "object" && error !== null) {
    const e = error as { message?: string; code?: string };
    if (e.message) return e.message;
    if (e.code) return e.code;
  }
  return String(error);
}
