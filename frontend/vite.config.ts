import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  base: "./",
  build: {
    target: "es2022",
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            { name: "xterm", test: /node_modules\/@xterm\// },
            { name: "radix", test: /node_modules\/@radix-ui\// },
            { name: "vendor", test: /node_modules\/(react|react-dom|zustand|diff)\// },
          ],
        },
      },
    },
  },
});
