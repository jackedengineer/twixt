import { getCollection } from "astro:content";

// The order a reader should meet the pages in. Anything not named here
// follows, alphabetically.
const order = [
  "docs",
  "docs/quickstart",
  "docs/agents",
  "docs/guides/verification",
  "docs/guides/email",
  "docs/guides/webhooks",
  "docs/guides/test-mode",
  "docs/guides/going-live",
  "docs/reference/errors",
  "docs/reference/limits",
];

export async function docsInOrder() {
  const pages = await getCollection("docs");
  const rank = (id: string) => {
    const i = order.indexOf(id);
    return i === -1 ? order.length : i;
  };
  return pages.sort((a, b) => rank(a.id) - rank(b.id) || a.id.localeCompare(b.id));
}

export function pathOf(id: string) {
  return `/${id}/`;
}
