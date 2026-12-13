import { CancellablePromise } from "../../node_modules/@wailsio/runtime/dist/cancellable.js";
import { Call as FixtureCall } from "./privacy-runtime";

export { Events } from "./privacy-runtime";

// Browser scenarios replace privacy-runtime with isolated service fixtures.
// Keep the real Wails promise contract at the adapter boundary in every case.
export const Call = {
  ByName(full: string, ...args: unknown[]) {
    return CancellablePromise.resolve(FixtureCall.ByName(full, ...args));
  },
};
