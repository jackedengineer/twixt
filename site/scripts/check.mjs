// Checks the built site against two promises:
//
//   1. Every error code the API can return has a page. Each error body
//      carries doc_url = https://twixt.jacked.dev/docs/errors/<code>, so a missing
//      page is a dead link in a customer's logs.
//   2. No page links to a path on this site that does not exist.
//
//   node scripts/check.mjs        (after `pnpm build`)
import { existsSync } from "node:fs";
import { readdir, readFile } from "node:fs/promises";
import { join, resolve } from "node:path";

const here = import.meta.dirname;
const dist = resolve(here, "../dist");
const source = resolve(here, "../../internal");
const problems = [];

async function walk(dir, keep) {
  const found = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) found.push(...(await walk(path, keep)));
    else if (keep(entry.name)) found.push(path);
  }
  return found;
}

// 1. Error codes: the Go source is the truth.
const inCode = new Set();
for (const file of await walk(source, (name) => name.endsWith(".go") && !name.endsWith("_test.go"))) {
  // Both forms the code uses: a field in a literal, and an assignment.
  for (const match of (await readFile(file, "utf8")).matchAll(/\bCode(?::\s+|\s+=\s+)"([a-z0-9_]+)"/g)) inCode.add(match[1]);
}
const documented = new Set(JSON.parse(await readFile(resolve(here, "../src/data/errors.json"), "utf8")).map((e) => e.code));
if (inCode.size < 20) problems.push(`found only ${inCode.size} error codes in ${source}; the search pattern no longer matches the code`);
for (const code of inCode) {
  if (!documented.has(code)) problems.push(`error code "${code}" is returned by the API but missing from src/data/errors.json`);
  else if (!existsSync(join(dist, "docs/errors", code, "index.html"))) problems.push(`error code "${code}" has no built page`);
}
for (const code of documented) {
  if (!inCode.has(code)) problems.push(`error code "${code}" is documented but the API never returns it`);
}

// 2. Links between pages.
const exists = (path) => {
  const clean = decodeURIComponent(path.split("#")[0].split("?")[0]);
  const target = join(dist, clean);
  return existsSync(target) && (!clean.endsWith("/") || existsSync(join(target, "index.html")));
};
const pages = await walk(dist, (name) => name.endsWith(".html"));
let links = 0;
for (const page of pages) {
  const html = await readFile(page, "utf8");
  for (const match of html.matchAll(/\s(?:href|src)="(\/[^"/][^"]*|\/)"/g)) {
    links++;
    const href = match[1];
    const path = href.split("#")[0].split("?")[0];
    // A directory link must end in a slash, or the host answers with a redirect.
    if (!exists(href) && !exists(path.endsWith("/") ? path : `${path}/`)) problems.push(`${page.slice(dist.length)} links to ${href}, which does not exist`);
    else if (!path.includes(".") && !path.endsWith("/")) problems.push(`${page.slice(dist.length)} links to ${href} without a trailing slash`);
  }
}
for (const file of ["llms.txt", "llms-full.txt", "openapi.yaml", "_headers", "robots.txt"]) {
  if (!existsSync(join(dist, file))) problems.push(`${file} was not built`);
}

// 3. Markdown twins. Every documentation page a person can read is also
// served as Markdown at the same address with .md added, and every link in
// what a model reads (the twins, llms.txt, llms-full.txt) leads somewhere.
const origin = "https://twixt.jacked.dev";
let twins = 0;
for (const page of pages) {
  const path = page.slice(dist.length).replace(/\/index\.html$/, "");
  if (path !== "/docs" && !path.startsWith("/docs/")) continue;
  if (path === "/docs/api" || path.startsWith("/docs/api/")) continue;
  twins++;
  if (!existsSync(join(dist, `${path}.md`))) problems.push(`${path}/ has no Markdown twin at ${path}.md`);
}
if (twins < 20) problems.push(`found only ${twins} documentation pages; the twin check no longer matches the build`);
const forModels = [...(await walk(dist, (name) => name.endsWith(".md"))), join(dist, "llms.txt"), join(dist, "llms-full.txt")];
for (const file of forModels) {
  if (!existsSync(file)) continue;
  const text = await readFile(file, "utf8");
  for (const match of text.matchAll(/\]\((\/[^)\s]*)\)/g)) problems.push(`${file.slice(dist.length)} has the relative link ${match[1]}; a model cannot follow it`);
  for (const match of text.matchAll(new RegExp(`\\]\\(${origin}(/[^)\\s]*)\\)`, "g"))) {
    links++;
    if (!exists(match[1])) problems.push(`${file.slice(dist.length)} links to ${match[1]}, which does not exist`);
  }
}

// A release must not publish legal pages that still say they are drafts.
if (process.env.SITE_RELEASE === "1") {
  for (const page of ["privacy", "terms"]) {
    if ((await readFile(join(dist, page, "index.html"), "utf8")).includes("data-draft")) {
      problems.push(`/${page}/ is still a draft: set PUBLIC_LEGAL_NAME, PUBLIC_LEGAL_ADDRESS, PUBLIC_CONTACT_EMAIL, PUBLIC_LEGAL_COURTS and PUBLIC_LEGAL_EFFECTIVE`);
    }
  }
}

if (problems.length) {
  console.error(problems.join("\n"));
  console.error(`\n${problems.length} problem(s).`);
  process.exit(1);
}
console.log(`${inCode.size} error codes each have a page; ${links} links across ${pages.length} pages resolve.`);
