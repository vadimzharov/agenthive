import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Served from "/" by fleet-manager's Go server (see internal/apiserver) --
// the build output in dist/ is the whole admin UI now, not a prototype.
export default defineConfig({
  plugins: [react()],
});
