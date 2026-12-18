import { CancellablePromise } from "../../node_modules/@wailsio/runtime/dist/cancellable.js";
import { Call as FixtureCall } from "./privacy-runtime";

export { Events } from "./privacy-runtime";

export const Clipboard = {
  Text: () => FixtureCall.ByName("Clipboard.Text"),
};

export const Browser = {
  async OpenURL(url: string) {
    window.open(url, "_blank", "noopener,noreferrer");
  },
};

// Browser scenarios replace privacy-runtime with isolated service fixtures.
// Keep the real Wails promise contract at the adapter boundary in every case.
export const Call = {
  ByName(full: string, ...args: unknown[]) {
    return CancellablePromise.resolve(FixtureCall.ByName(full, ...args));
  },
};
