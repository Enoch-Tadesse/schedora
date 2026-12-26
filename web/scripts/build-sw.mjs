// Builds dist/sw.js after the app build: bundles src/sw/sw.ts with the
// Workbox runtime and injects the precache list of the files in dist/.
// Hashed files under assets/ need no revision; everything else gets a
// content hash so an unchanged file is not downloaded again.

import { createHash } from "node:crypto";
import { readdir, readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.join(root, "dist");

// The map needs the network for its tiles anyway.
const SKIP = [/^sw\.js$/, /^assets\/(PlaceMap|ResultsMap|leaflet)-/, /^photos\//, /^\.vite\//, /\.map$/, /\.txt$/];
const HASHED = /^assets\/.+-[A-Za-z0-9_-]{8,}\.\w+$/;

async function listFiles(dir, prefix = "") {
  const out = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const rel = prefix ? `${prefix}/${entry.name}` : entry.name;
    if (entry.isDirectory()) {
      out.push(...(await listFiles(path.join(dir, entry.name), rel)));
    } else {
      out.push(rel);
    }
  }
  return out;
}

const files = (await listFiles(dist)).filter((file) => !SKIP.some((pattern) => pattern.test(file))).sort();

const manifest = await Promise.all(
  files.map(async (file) => ({
    url: `/${file}`,
    revision: HASHED.test(file)
      ? null
      : createHash("sha256")
          .update(await readFile(path.join(dist, file)))
          .digest("hex")
          .slice(0, 16),
  })),
);

await build({
  configFile: false,
  root,
  logLevel: "warn",
  define: {
    "self.__WB_MANIFEST": JSON.stringify(manifest),
    "process.env.NODE_ENV": JSON.stringify("production"),
  },
  build: {
    outDir: dist,
    emptyOutDir: false,
    copyPublicDir: false,
    sourcemap: false,
    minify: true,
    lib: {
      entry: path.join(root, "src/sw/sw.ts"),
      formats: ["iife"],
      name: "schedoraServiceWorker",
      fileName: () => "sw.js",
    },
  },
});

console.log(`sw.js: ${manifest.length} files precached`);
