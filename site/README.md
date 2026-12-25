# Twixt site

The public site: the landing page at `/`, the guides under `/docs`, and an
API reference generated from [`api/openapi.yaml`](../api/openapi.yaml). It
is static files, built with Astro and Starlight.

```bash
pnpm install
pnpm dev      # http://localhost:4321
pnpm build    # type-check and build to dist/
pnpm check    # every error code has a page, and no link is broken
pnpm serve    # dist/ with the production headers, as the host serves it
```

## What lives where

| Path | What it is |
|---|---|
| `src/pages/index.astro` | The landing page |
| `src/content/docs/docs/` | The guides, in Markdown |
| `src/data/errors.json` | Every error code: what it means and what to do |
| `src/pages/docs/errors/` | The error index and a page per code, from that file |
| `src/pages/llms.txt.ts`, `llms-full.txt.ts`, `openapi.yaml.ts` | The docs for language models, and the contract |
| `src/styles/tokens.css` | The same colours and type as the dashboard |
| `public/_headers` | Security headers, in the format Cloudflare Pages reads |

## Rules

- **Say only what is true today.** If something works in test mode only,
  the page says so. No prices, and no dates for things not built.
- **Every error code has a page.** Each error the API returns carries
  `doc_url: https://twixt.jacked.dev/docs/errors/<code>`. When you add a code to the
  API, add it to `src/data/errors.json`; `pnpm check` fails until you do,
  and fails if a documented code no longer exists.
- **Examples match the contract.** Field names and values in the guides
  come from `api/openapi.yaml`. The API reference is generated from it, so
  it cannot drift.
- **Links to other pages end in a slash.**

| Variable | Purpose | Default |
|---|---|---|
| `SITE_URL` | This site's own address | `https://twixt.jacked.dev` |
| `PUBLIC_API_URL` | The API address shown in examples on the landing page | `https://api.twixt.jacked.dev` |
| `PUBLIC_DASHBOARD_URL` | Where "Get a test key" and "Sign in" lead | `https://app.twixt.jacked.dev` |

## Privacy policy and terms

`/privacy/` and `/terms/` are drafts until the operator's details are set.
While any of these is missing, both pages carry a "Draft" notice:

| Variable | Example |
|---|---|
| `PUBLIC_LEGAL_NAME` | The legal name of whoever operates Twixt |
| `PUBLIC_LEGAL_ADDRESS` | Their postal address |
| `PUBLIC_CONTACT_EMAIL` | Where privacy requests and questions go |
| `PUBLIC_LEGAL_COURTS` | The city whose courts hear disputes |
| `PUBLIC_LEGAL_EFFECTIVE` | The date the pages take effect, such as `1 January 2027` |

A deploy runs `SITE_RELEASE=1 pnpm check`, which fails while either page is
still a draft. The privacy policy states what the code does: if you change
what Twixt stores, who handles it or how long it is kept, change the page
in the same pull request.
