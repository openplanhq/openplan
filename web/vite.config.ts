import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) }
  },
  server: {
    port: 5173,
    proxy: {
      "/healthz": "http://localhost:8081",
      // The workload identity issuer's documents, which a cloud fetches.
      "/oidc/": "http://localhost:8081",
      "/v1": "http://localhost:8081"
    }
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    // Dates render in the viewer's time zone; pin it so a formatted time
    // reads the same on every machine.
    env: { TZ: "UTC" },
    // Every test starts from real globals, env and mocks, so no test depends
    // on what an earlier one stubbed.
    restoreMocks: true,
    unstubGlobals: true,
    unstubEnvs: true
  }
});
