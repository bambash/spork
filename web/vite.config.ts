import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// Node loads this file and the one it imports, so the import names the file
// with its extension.
import { daemonProxy } from "./devProxy.ts";

// The control listener of the daemon (docs/design.md 2.1).
const DAEMON = "http://127.0.0.1:7776";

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
    // The tokens use oklch() and light-dark(), and the style sheets use
    // :has(). These are the first browser versions that have all three, so
    // the build keeps them as written. An older target would turn each token
    // into a pair of fixed colours, and a data-theme attribute inside the
    // page would stop working.
    cssTarget: ["chrome123", "edge123", "firefox121", "safari17.5"],
    // Every asset stays a file. Without this the build puts a small one into
    // the page as a `data:` address, and the policy of the server would have
    // to allow such addresses.
    assetsInlineLimit: 0,
  },
  server: {
    port: 5173,
    strictPort: true,
    fs: {
      // A test compares docs/brand.md with the tokens. The document is outside
      // this folder, so the list names it.
      allow: [".", "../docs"],
    },
    proxy: {
      "/api": daemonProxy(DAEMON),
    },
  },
  test: {
    environment: "jsdom",
    globals: false,
    setupFiles: ["./src/test-setup.ts"],
    css: true,
  },
});
