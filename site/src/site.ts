// Where the other parts of Twixt live. A deploy sets these; the defaults are
// the production addresses, so a local build links to the real thing.
const env = import.meta.env;

export const site = {
  name: "Twixt",
  tagline: "One API for verification codes and transactional email.",
  url: (env.SITE ?? "https://twixt.in").replace(/\/$/, ""),
  api: (env.PUBLIC_API_URL ?? "https://api.twixt.in").replace(/\/$/, ""),
  dashboard: (env.PUBLIC_DASHBOARD_URL ?? "https://app.twixt.in").replace(/\/$/, ""),
  repo: "https://github.com/jackedengineer/twixt",
};
