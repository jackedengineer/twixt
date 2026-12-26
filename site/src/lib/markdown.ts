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
    .replace(/^[ \t]*<LinkCard title="([^"]+)" href="([^"]+)" description="([^"]+)" \/>[ \t]*$/gm, "- [$1]($2): $3")
    .replace(/^[ \t]*<\/?(Tabs|TabItem|Steps|CardGrid)[^>]*>[ \t]*$\n?/gm, "")
    .replace(/\]\((\/[^)\s]*)\)/g, (_, target: string) => `](${absolute(target)})`)
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

// What every twin starts and ends with: who it is, where its page for
// people lives, and where the rest of the documentation is.
function frame(title: string, description: string | undefined, path: string, body: string): string {
  const quote = (text: string) => JSON.stringify(text);
  return [
    "---",
    `title: ${quote(title)}`,
    ...(description ? [`description: ${quote(description)}`] : []),
    `url: ${site.url}${path}`,
    "---",
    "",
    `# ${title}`,
    "",
    ...(description ? [description, ""] : []),
    body.trim(),
    "",
    "---",
    "",
    `All documentation: ${site.url}/llms.txt. The API contract: ${site.url}/openapi.yaml.`,
    "",
  ].join("\n");
}

export function pageMarkdown(page: Page): string {
  const path = page.id === "docs" ? "/docs/" : `/${page.id}/`;
  return frame(page.data.title, page.data.description, path, toMarkdown(page.body ?? ""));
}

export function errorMarkdown(error: ErrorCode): string {
  const body = [
    `- Type: \`${error.type}\``,
    `- HTTP status: ${error.status}`,
    "",
    "## What to do",
    "",
    error.fix,
    "",
    "The response itself carries a `suggestion` written for the exact request that failed, and a `request_id` to quote if you need help.",
    "",
    `All error codes: ${site.url}/docs/errors.md`,
  ].join("\n");
  return frame(error.code, error.meaning, `/docs/errors/${error.code}/`, body);
}

export function errorIndexMarkdown(): string {
  const cell = (text: string) => text.replace(/\|/g, "\\|");
  const types = [...new Set(errors.map((e) => e.type))].sort();
  const sections = types.flatMap((type) => [
    `## ${type}`,
    "",
    "| Code | Status | What it means | What to do |",
    "|---|---|---|---|",
    ...errors
      .filter((e) => e.type === type)
      .map((e) => `| [\`${e.code}\`](${site.url}/docs/errors/${e.code}.md) | ${e.status} | ${cell(e.meaning)} | ${cell(e.fix)} |`),
    "",
  ]);
  const body = [
    "Every response that is not a success has the same body. `code` is stable and safe to branch on; `suggestion` says what to do next; `doc_url` links to the page for that code.",
    "",
    `The shape and its fields: ${site.url}/docs/reference/errors.md`,
    "",
    ...sections,
  ].join("\n");
  return frame("Errors", "Every error code the Twixt API returns, what it means and what to do about it.", "/docs/errors/", body);
}

export const markdownHeaders = { "Content-Type": "text/markdown; charset=utf-8" };
