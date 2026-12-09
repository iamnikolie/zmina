// stamp writes internal/ui/static/app/source.sum: the sha256 of the page's sources as they were built. A Go test
// computes it again from web/ and fails when the two differ, so a change to the page that was not built is caught
// without Node (cmd/ui_web_test.go keeps the same list and order).
import { createHash } from "node:crypto";
import { readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { join, relative } from "node:path";

const root = new URL(".", import.meta.url).pathname;
const walk = (dir) => readdirSync(dir).flatMap((n) => {
  const p = join(dir, n);
  return statSync(p).isDirectory() ? walk(p) : [p];
});
const files = [...walk(join(root, "src")), ...["index.html", "package.json", "package-lock.json", "tsconfig.json", "vite.config.ts"].map((n) => join(root, n))]
  .map((p) => relative(root, p).split("\\").join("/"))
  .sort();
const h = createHash("sha256");
for (const f of files) {
  h.update(f + "\0");
  h.update(readFileSync(join(root, f)));
  h.update("\0");
}
writeFileSync(join(root, "../internal/ui/static/app/source.sum"), h.digest("hex") + "\n");
