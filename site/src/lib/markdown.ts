// The Markdown twin of every documentation page. A coding agent that
// fetches /docs/quickstart.md gets the page without navigation, styling or
// scripts, with every link absolute so it can be followed from anywhere.
import errors from "../data/errors.json";
import { site } from "../site";

type Page = { id: string; body?: string; data: { title: string; description?: string } };
type ErrorCode = (typeof errors)[number];

// The Markdown address of a page of this site, or null when the page has
// no twin. The API reference has none: its source is /openapi.yaml.
export function markdownPath(pathname: string): string | null {
  const path = pathname.replace(/\/+$/, "");
  if (path !== "/docs" && !path.startsWith("/docs/")) return null;
  if (path === "/docs/api" || path.startsWith("/docs/api/")) return null;
  // A file, such as a twin itself, is not a page.
  if (path.slice(path.lastIndexOf("/")).includes(".")) return null;
  return `${path}.md`;
}

// Links between pages point at the Markdown twins, so an agent that
// follows one stays in Markdown. Everything else on this site becomes an
// absolute link to the page a person would open.
function absolute(target: string): string {
  const [path, fragment] = target.split("#");
  const twin = markdownPath(path);
  return `${site.url}${twin ?? path}${fragment ? `#${fragment}` : ""}`;
}

// Guides may be written in MDX, with tabs for each language. In Markdown a
// tab becomes a bold label above its code block.
export function toMarkdown(body: string): string {
  return body
    .replace(/^import .*$\n/gm, "")
    .replace(/^[ \t]*<TabItem label="([^"]+)"[^>]*>[ \t]*$/gm, "**$1**")
    .replace(/^[ \t]*<\/?(Tabs|TabItem|Steps)[^>]*>[ \t]*$\n?/gm, "")
    .replace(/\]\((\/[^)\s]*)\)/g, (_, target: string) => `](${absolute(target)})`)
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

export function pageMarkdown(page: Page): string {
  const path = page.id === "docs" ? "/docs/" : `/${page.id}/`;
  return [
    `# ${page.data.title}`,
    "",
    ...(page.data.description ? [`> ${page.data.description}`, ""] : []),
    `Source: ${site.url}${path}`,
    "",
    toMarkdown(page.body ?? ""),
    "",
  ].join("\n");
}

export function errorMarkdown(error: ErrorCode): string {
  return [
    `# ${error.code}`,
    "",
    `> ${error.meaning}`,
    "",
    `Source: ${site.url}/docs/errors/${error.code}/`,
    "",
    `- Type: \`${error.type}\``,
    `- HTTP status: ${error.status}`,
    "",
    "## What it means",
    "",
    error.meaning,
    "",
    "## What to do",
    "",
    error.fix,
    "",
    "The response itself carries a `suggestion` written for the exact request that failed, and a `request_id` to quote if you need help.",
    "",
    `All error codes: ${site.url}/docs/errors.md`,
    "",
  ].join("\n");
}

export function errorIndexMarkdown(): string {
  const types = [...new Set(errors.map((e) => e.type))].sort();
  const sections = types.flatMap((type) => [
    `## ${type}`,
    "",
    "| Code | Status | What it means |",
    "|---|---|---|",
    ...errors
      .filter((e) => e.type === type)
      .map((e) => `| [\`${e.code}\`](${site.url}/docs/errors/${e.code}.md) | ${e.status} | ${e.meaning.replace(/\|/g, "\\|")} |`),
    "",
  ]);
  return [
    "# Errors",
    "",
    "> Every error code the Twixt API returns, what it means and what to do about it.",
    "",
    `Source: ${site.url}/docs/errors/`,
    "",
    "Every response that is not a success has the same body. `code` is stable and safe to branch on; `suggestion` says what to do next; `doc_url` links to the page for that code.",
    "",
    `The shape and its fields: ${site.url}/docs/reference/errors.md`,
    "",
    ...sections,
  ].join("\n");
}

export const markdownHeaders = { "Content-Type": "text/markdown; charset=utf-8" };
