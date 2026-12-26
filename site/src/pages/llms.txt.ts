// An index of the documentation for language models: what Twixt is, the
// rules an integration must follow, and a link to every page.
import type { APIRoute } from "astro";
import errors from "../data/errors.json";
import { docsInOrder } from "../lib/docs";
import { site } from "../site";

const sections: [string, (id: string) => boolean][] = [
  ["Start here", (id) => !id.includes("/guides/") && !id.includes("/reference/")],
  ["Guides", (id) => id.includes("/guides/")],
  ["Reference", (id) => id.includes("/reference/")],
];

export const GET: APIRoute = async () => {
  const pages = await docsInOrder();
  const lines = [
    `# ${site.name}`,
    "",
    `> ${site.tagline} Create a verification, check the code the person typed, and read why any message failed. Send transactional email from your own domain with the same key.`,
    "",
    "Things to know before writing an integration:",
    "",
    `- The API is at ${site.api}. Authenticate with \`Authorization: Bearer <key>\`.`,
    "- Keys starting `sk_test_` are test mode: nothing is sent, nothing is charged, and the code is always `123456`.",
    "- Live SMS and WhatsApp sending are not available yet. Test mode simulates them. Live email works.",
    "- A wrong code is a `200` with `valid: false`, not an error.",
    "- Send an `Idempotency-Key` header on every `POST` so a retry is safe.",
    "- Every error has a stable `code` and a `suggestion` that says what to do next.",
    "",
    "Every page below is Markdown. Any other documentation page is too: add `.md` to its address, so /docs/quickstart/ is also /docs/quickstart.md.",
    "",
    "## Contract",
    "",
    `- [OpenAPI contract](${site.url}/openapi.yaml): every endpoint, field and example`,
    `- [All documentation as one file](${site.url}/llms-full.txt)`,
    "",
    ...sections.flatMap(([heading, wanted]) => [
      `## ${heading}`,
      "",
      ...pages.filter((p) => wanted(p.id)).map((p) => `- [${p.data.title}](${site.url}/${p.id}.md)${p.data.description ? `: ${p.data.description}` : ""}`),
      "",
    ]),
    "## Errors",
    "",
    `- [Every error code](${site.url}/docs/errors.md): ${errors.length} codes, each with its own page at ${site.url}/docs/errors/<code>.md`,
    "- The `doc_url` in an error response is the page for that code. Add `.md` to it, without the trailing slash, for Markdown.",
    "",
  ];
  return new Response(lines.join("\n"), { headers: { "Content-Type": "text/plain; charset=utf-8" } });
};
