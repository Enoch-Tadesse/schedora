import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

const apiTarget = process.env.VITE_API_TARGET ?? "http://127.0.0.1:8080";

const api = { target: apiTarget, changeOrigin: false };
const proxy = { "/v1": api, "/media": api, "/qr": api };

const headers = Object.fromEntries(
  [...readFileSync(new URL("security-headers.conf", import.meta.url), "utf8").matchAll(/^add_header (\S+) "(.+)" always;$/gm)].map(([, name, value]) => [name, value]),
);

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("src", import.meta.url)) },
  },
  server: {
    proxy,
  },
  preview: {
    proxy,
    headers,
  },
  build: {
    rollupOptions: {
      output: {
        // The map gets a name so that the offline cache can leave it out.
        chunkFileNames: (chunk) => (chunk.moduleIds.some((id) => id.includes("/leaflet/")) ? "assets/leaflet-[hash].js" : "assets/[name]-[hash].js"),
      },
    },
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: "./src/test/setup.ts",
    testTimeout: 20_000,
  },
});
