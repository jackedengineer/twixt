// Runs on Cloudflare Pages in front of the documentation only (see
// public/_routes.json). It does two things a static host cannot:
//
//   1. A client that asks for Markdown (Accept: text/markdown) at a page's
//      own address is given the page's Markdown twin.
//   2. Every documentation page names its twin and the index for models in
//      a Link header, so a tool can find them without parsing HTML.
//
// If anything here fails, the page is served as it would be without it.
const twinOf = (pathname) => {
  const path = pathname.replace(/\/+$/, "");
  if (path !== "/docs" && !path.startsWith("/docs/")) return null;
  if (path === "/docs/api" || path.startsWith("/docs/api/")) return null;
  if (path.slice(path.lastIndexOf("/")).includes(".")) return null;
  return `${path}.md`;
};

export async function onRequest({ request, next, env }) {
  const url = new URL(request.url);
  const twin = twinOf(url.pathname);
  if (!twin || (request.method !== "GET" && request.method !== "HEAD")) return next();

  try {
    if ((request.headers.get("Accept") ?? "").includes("text/markdown")) {
      const markdown = await env.ASSETS.fetch(new Request(new URL(twin, url), { method: request.method }));
      if (markdown.ok) {
        const response = new Response(markdown.body, markdown);
        response.headers.set("Content-Type", "text/markdown; charset=utf-8");
        response.headers.set("Content-Location", twin);
        response.headers.append("Vary", "Accept");
        return response;
      }
    }
    const page = await next();
    if (!(page.headers.get("Content-Type") ?? "").includes("text/html")) return page;
    const response = new Response(page.body, page);
    response.headers.append("Link", `<${twin}>; rel="alternate"; type="text/markdown"`);
    response.headers.append("Link", `</llms.txt>; rel="llms-txt"`);
    response.headers.append("Vary", "Accept");
    return response;
  } catch {
    return next();
  }
}
