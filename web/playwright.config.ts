import { createRequire } from "node:module";
import path from "node:path";
import { defineConfig, devices } from "@playwright/test";

const nodeModulesPath = path.resolve(import.meta.dirname, "node_modules");
process.env.NODE_PATH = process.env.NODE_PATH
  ? `${nodeModulesPath}${path.delimiter}${process.env.NODE_PATH}`
  : nodeModulesPath;
const require = createRequire(import.meta.url);
const nodeModule = require("node:module") as { _initPaths?: () => void };
nodeModule._initPaths?.();

export default defineConfig({
  testDir: "../tests/e2e",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: "list",
  use: {
    baseURL: "http://127.0.0.1:4173",
    trace: "on-first-retry",
    // Accessibility checks must not measure colours halfway through a fade.
    contextOptions: { reducedMotion: "reduce" },
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
    },
  ],
  webServer: {
    command: "npm run preview -- --host 127.0.0.1 --port 4173",
    cwd: import.meta.dirname,
    url: "http://127.0.0.1:4173",
    reuseExistingServer: !process.env.CI,
  },
});
