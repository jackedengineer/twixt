// Serves the built dashboard the way a static host does, for testing a
// production build locally: files from dist/, the headers in dist/_headers,
// and index.html for every path that is not a file.
//
//   node scripts/serve-dist.mjs [port]
//
// It understands only what this project's own _headers file uses: a path
// that is exactly "/*" or ends in "/*", followed by indented headers.
import { createServer } from "node:http";
import { readFile } from "node:fs/promises";
import { extname, join, normalize, resolve } from "node:path";

const root = resolve(import.meta.dirname, "../dist");
const port = Number(process.argv[2] ?? 4173);
const types = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".svg": "image/svg+xml",
  ".woff2": "font/woff2",
  ".txt": "text/plain; charset=utf-8",
};

const rules = [];
for (const line of (await readFile(join(root, "_headers"), "utf8")).split("\n")) {
  if (!line.trim() || line.startsWith("#")) continue;
  if (!/^\s/.test(line)) rules.push({ prefix: line.trim().replace(/\*$/, ""), headers: [] });
  else {
    const at = line.indexOf(":");
    rules.at(-1).headers.push([line.slice(0, at).trim(), line.slice(at + 1).trim()]);
  }
}

createServer(async (req, res) => {
  const path = normalize(decodeURIComponent(new URL(req.url, "http://x").pathname));
  for (const rule of rules) if (path.startsWith(rule.prefix)) for (const [k, v] of rule.headers) res.setHeader(k, v);
  let file = join(root, path);
  let body;
  try {
    if (!file.startsWith(root) || path.endsWith("/") || path.startsWith("/_")) throw new Error("not a file");
    body = await readFile(file);
  } catch {
    file = join(root, "index.html");
    body = await readFile(file);
  }
  res.setHeader("Content-Type", types[extname(file)] ?? "application/octet-stream");
  res.end(body);
}).listen(port, () => console.log(`dist served on http://localhost:${port}`));
