# Twixt dashboard

The web app for people: a quickstart, every message with its timeline, and
API keys. It talks only to the `/dashboard` routes of the API
([contract](../api/dashboard.yaml)) and holds no credentials: the session is
an `HttpOnly` cookie.

```bash
pnpm install
pnpm dev        # http://localhost:5173, proxying /dashboard to the API on :8080
node scripts/contrast.mjs   # every text/background pair must meet WCAG AA
pnpm e2e        # click through every screen against the real API
pnpm e2e:built  # the same for a production build, served as it is deployed
```

## Building for production

The app is static files. A build must be told where the API is, and fails
if it is not:

```bash
VITE_API_URL=https://api.example.com VITE_PUBLIC_API_URL=https://api.example.com pnpm build
```

`dist/` then holds the app plus two files a static host reads, in the
format Cloudflare Pages and Netlify share:

- `_headers`: security headers. The content policy allows scripts, styles
  and fonts only from the app and connections only to the API.
- `_redirects`: serves the app for every path, since it does its own routing.

The API must name the app's origin in `TWIXT_DASHBOARD_ORIGIN`, and the two
must share a registrable domain (`app.example.com` and `api.example.com`)
so the session cookie is sent. `pnpm e2e:built` proves the arrangement
works: it serves a real build from one origin against an API on another.

## Conventions

- **Tokens, not colours.** Components use the tokens in
  [`src/styles.css`](src/styles.css): one accent, one grey scale, three
  status colours. Add a pair to `scripts/contrast.mjs` when you add a token.
- **Status is an icon, a word and a colour together**, through `<Status>`.
- **IDs, phone numbers and addresses are monospaced**, through `<Mono>`.
- **Filters live in the URL**, so any view can be shared.
- **Errors show the API's own message and suggestion**, through
  `<ErrorNote>`.
- **Nothing moves unless the person caused it.** Dialogs fade in for 150 ms;
  nothing else animates.
- **Few dependencies.** React, React Router, TanStack Query, Tailwind and
  Lucide icons. Dialogs use the native `<dialog>` element.

| Variable | Purpose |
|---|---|
| `VITE_API_URL` | The origin of the dashboard API. Required to build; unused by `pnpm dev`, which proxies |
| `VITE_PUBLIC_API_URL` | The public API address shown in code samples. Required to build |
