import base from "../../vite.config.ts";
import { fileURLToPath } from "node:url";

// Explicit test entry only: production builds always use the real Wails runtime.
export default {
  ...base,
  root: fileURLToPath(new URL("../..", import.meta.url)),
  resolve: { alias: [{ find: "@wailsio/runtime", replacement: fileURLToPath(new URL("./runtime-adapter.ts", import.meta.url)) }] },
  server: { host: "127.0.0.1", port: 5194, strictPort: true },
};
