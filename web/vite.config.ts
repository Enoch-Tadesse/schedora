import { readFileSync } from "node:fs";

import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

const apiTarget = process.env.VITE_API_TARGET ?? "http://127.0.0.1:8080";

const api = { target: apiTarget, changeOrigin: false };
const proxy = { "/v1": api, "/media": api, "/qr": api };

const headers = Object.fromEntries(
  [...readFileSync(new URL("security-headers.conf", import.meta.url), "utf8").matchAll(/^add_header (\S+) "(.+)" always;$/gm)].map(([, name, value]) => [name, value]),
);

export default defineConfig({
  plugins: [react()],
  server: {
    proxy,
  },
  preview: {
    proxy,
    headers,
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: "./src/test/setup.ts",
    testTimeout: 20_000,
  },
});
