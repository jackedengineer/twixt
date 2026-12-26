// Every guide as Markdown, at the page's own address with .md added:
// /docs/quickstart/ is also /docs/quickstart.md.
import type { APIRoute, GetStaticPaths } from "astro";
import { docsInOrder } from "../lib/docs";
import { markdownHeaders, pageMarkdown } from "../lib/markdown";

export const getStaticPaths: GetStaticPaths = async () =>
  (await docsInOrder()).map((page) => ({ params: { slug: page.id }, props: { page } }));

export const GET: APIRoute = ({ props }) => new Response(pageMarkdown(props.page), { headers: markdownHeaders });
