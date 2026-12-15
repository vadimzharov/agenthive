import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Served from "/" by fleet-manager's Go server (see internal/apiserver) --
// the build output in dist/ is the whole admin UI now, not a prototype.
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      "/api": process.env.AGENTHIVE_API_PROXY || "http://127.0.0.1:8080",
    },
  },
});
