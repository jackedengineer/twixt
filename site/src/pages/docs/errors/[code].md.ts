// One error code as Markdown. An agent handed a doc_url can add .md to it.
import type { APIRoute, GetStaticPaths } from "astro";
import errors from "../../../data/errors.json";
import { errorMarkdown, markdownHeaders } from "../../../lib/markdown";

export const getStaticPaths: GetStaticPaths = () => errors.map((error) => ({ params: { code: error.code }, props: { error } }));

export const GET: APIRoute = ({ props }) => new Response(errorMarkdown(props.error), { headers: markdownHeaders });
