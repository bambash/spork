import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// The build goes straight into the directory that the Go build embeds.
// public/.gitkeep is copied there, so emptying the directory keeps the
// committed keep file.
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    sourcemap: false,
    target: "es2022",
  },
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": { target: "http://127.0.0.1:7776", changeOrigin: false },
      "/auth": { target: "http://127.0.0.1:7776", changeOrigin: false },
    },
  },
  test: {
    environment: "jsdom",
    globals: false,
    setupFiles: ["./src/test-setup.ts"],
    css: true,
  },
});
