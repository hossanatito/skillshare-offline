import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The dashboard lives in dashboard/ and is built into dist/, which the Worker
// serves. `npm run dev:dashboard` proxies /api to `wrangler dev` on 8787.
export default defineConfig({
  root: "dashboard",
  plugins: [react()],
  // The code is React's; Preact's compatibility layer runs it in a tenth of
  // the size, which keeps the Worker's upload small.
  resolve: {
    alias: {
      react: "preact/compat",
      "react-dom/client": "preact/compat/client",
      "react-dom": "preact/compat",
      "react/jsx-runtime": "preact/jsx-runtime",
      "react/jsx-dev-runtime": "preact/jsx-dev-runtime",
    },
  },
  build: { outDir: "../dist", emptyOutDir: true },
  server: { proxy: { "/api": "http://localhost:8787" } },
});
