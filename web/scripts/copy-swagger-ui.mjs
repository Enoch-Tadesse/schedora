// Copies the Swagger UI assets the API embeds at /swagger/index.html.
// The copies are build output (git-ignored); run this before building the API binary.
import { copyFileSync, mkdirSync } from "node:fs";
import path from "node:path";

const root = path.resolve(import.meta.dirname, "..", "..");
const source = path.join(root, "web", "node_modules", "swagger-ui-dist");
const target = path.join(root, "internal", "delivery", "http", "swaggerui", "vendor");

mkdirSync(target, { recursive: true });
for (const file of ["swagger-ui-bundle.js", "swagger-ui.css"]) {
  copyFileSync(path.join(source, file), path.join(target, file));
}
console.log(`copied Swagger UI assets to ${path.relative(root, target)}`);
