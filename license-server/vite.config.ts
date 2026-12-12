import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The dashboard lives in dashboard/ and is built into dist/, which the Worker
// serves. `npm run dev:dashboard` proxies /api to `wrangler dev` on 8787.
export default defineConfig({
  root: "dashboard",
  plugins: [react()],
  build: { outDir: "../dist", emptyOutDir: true },
  server: { proxy: { "/api": "http://localhost:8787" } },
});
