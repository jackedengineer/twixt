// The list of every error code, as Markdown.
import type { APIRoute } from "astro";
import { errorIndexMarkdown, markdownHeaders } from "../../lib/markdown";

export const GET: APIRoute = () => new Response(errorIndexMarkdown(), { headers: markdownHeaders });
