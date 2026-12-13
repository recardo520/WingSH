import { desktopCall, errorText, type TerminalView } from "../../api";
import type { DesktopMethods } from "../../api/desktopContract";
import { message } from "../../shared/i18n";
import { sortTerminalsChronologically } from "./stores/coreDataStore";

const TERMINALS_PAGE_LIMIT = 200;
const MAX_TERMINAL_PAGES = 16;

export async function fetchAllTerminals(signal: AbortSignal): Promise<{
  items: TerminalView[];
  complete: boolean;
  error: import("../../shared/i18n/translate").DisplayMessage;
}> {
  const collected: TerminalView[] = [];
  const seenIds = new Set<string>();
  const seenTokens = new Set<string>();
  let pageToken = "";

  for (let pageIndex = 0; pageIndex < MAX_TERMINAL_PAGES; pageIndex++) {
    const params = pageToken
      ? { limit: TERMINALS_PAGE_LIMIT, page_token: pageToken }
      : { limit: TERMINALS_PAGE_LIMIT };
    let page: DesktopMethods["Terminals"]["result"];
    try {
      signal.throwIfAborted();
      const call = desktopCall("Terminals", params);
      const cancel = () => call.cancel?.();
      signal.addEventListener("abort", cancel);
      try { page = await call; } finally { signal.removeEventListener("abort", cancel); }
    } catch (error) {
      return { items: collected, complete: false, error: errorText(error) };
    }
    if (!Array.isArray(page?.items) || (page.next_page_token != null && typeof page.next_page_token !== "string")) {
      return { items: collected, complete: false, error: message("终端列表响应无效。", "Invalid terminal list response.") };
    }
    const items = page.items;
    for (const item of items) {
      if (!seenIds.has(item.id)) {
        seenIds.add(item.id);
        collected.push(item);
      }
    }
    const nextToken = page.next_page_token ?? "";
    if (!nextToken) {
      return { items: collected, complete: true, error: "" };
    }
    if (seenTokens.has(nextToken)) {
      return {
        items: collected,
        complete: false,
        error: message(
          "终端列表分页重复，当前状态可能不完整。",
          "Terminal pagination repeated; the current list may be incomplete.",
        ),
      };
    }
    seenTokens.add(nextToken);
    pageToken = nextToken;
  }
  return {
    items: collected,
    complete: false,
    error: message(
      "终端列表超过分页上限，当前状态可能不完整。",
      "The terminal list exceeded its page limit and may be incomplete.",
    ),
  };
}

export type CreatedTerminals = Map<string, { terminal: TerminalView; minEpoch: number }>;

export function reconcileTerminals(terminalRefresh: Awaited<ReturnType<typeof fetchAllTerminals>>,
  created: CreatedTerminals, myEpoch: number) {
  const serverItems = terminalRefresh.items;
  const serverIds = new Set(serverItems.map((t) => t.id));
  const merged = [...serverItems];
  for (const [id, entry] of created.entries()) {
    if (serverIds.has(id) || (terminalRefresh.complete && myEpoch >= entry.minEpoch)) {
      created.delete(id);
    } else {
      merged.push(entry.terminal);
    }
  }
  return {
    items: sortTerminalsChronologically(merged),
    complete: terminalRefresh.complete,
  };
}
