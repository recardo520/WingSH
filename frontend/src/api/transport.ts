import { Browser, Call, Clipboard, type CancellablePromise } from "@wailsio/runtime";
import type { Failure } from "./types/common";
import type { DesktopMethods } from "./desktopContract";

export function openExternalURL(url: `https://${string}`) {
  return Browser.OpenURL(url);
}

export function readClipboardText(): Promise<string> {
  return Clipboard.Text();
}

export function desktopCall<M extends keyof DesktopMethods>(
  method: M,
  ...args: DesktopMethods[M]["args"]
): CancellablePromise<DesktopMethods[M]["result"]> {
  return Call.ByName(
    `wingsh/internal/desktop.Service.${method}`,
    ...args,
  ).then((result: unknown) => result as DesktopMethods[M]["result"], (error: unknown) => {
    const cause = (error as { cause?: unknown })?.cause;
    if (
      cause &&
      typeof cause === "object" &&
      typeof (cause as Failure).code === "string"
    )
      throw cause;
    throw error;
  });
}
