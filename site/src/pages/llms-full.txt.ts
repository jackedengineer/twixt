// Every documentation page as Markdown in one file, followed by the error
// codes, for a model that would rather read everything once.
import type { APIRoute } from "astro";
import errors from "../data/errors.json";
import { docsInOrder, pathOf } from "../lib/docs";
import { toMarkdown } from "../lib/markdown";
import { site } from "../site";

export const GET: APIRoute = async () => {
  const pages = await docsInOrder();
  const parts = pages.map((p) => `# ${p.data.title}\n\nSource: ${site.url}${pathOf(p.id)}\n\n${toMarkdown(p.body ?? "")}\n`);
  const codes = errors.map((e) => `## ${e.code}\n\n- Type: \`${e.type}\`\n- HTTP status: ${e.status}\n\n${e.meaning}\n\nWhat to do: ${e.fix}\n`);
  const body = [...parts, `# Error codes\n\nSource: ${site.url}/docs/errors/\n`, ...codes].join("\n---\n\n");
  return new Response(body, { headers: { "Content-Type": "text/plain; charset=utf-8" } });
};
