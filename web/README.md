# Twixt dashboard

The web app for people: a quickstart, every message with its timeline, and
API keys. It talks only to the `/dashboard` routes of the API
([contract](../api/dashboard.yaml)) and holds no credentials: the session is
an `HttpOnly` cookie.

```bash
pnpm install
pnpm dev        # http://localhost:5173, proxying /dashboard to the API on :8080
pnpm build      # type-check and build to dist/
node scripts/contrast.mjs   # every text/background pair must meet WCAG AA
```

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
| `VITE_API_URL` | Where the dashboard API lives, if not the app's own origin |
| `VITE_PUBLIC_API_URL` | The public API address shown in code samples |
