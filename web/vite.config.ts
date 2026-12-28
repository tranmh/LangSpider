import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [react()],
  build: {
    // Embedded into the Go binary. public/.gitkeep restores the tracked
    // placeholder after the directory is emptied.
    outDir: "../internal/api/dist",
    emptyOutDir: true,
  },
  server: {
    proxy: { "/api": "http://127.0.0.1:8080" },
  },
});
