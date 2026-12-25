// Where the other parts of Twixt live. A deploy sets these; the defaults are
// the production addresses, so a local build links to the real thing.
const env = import.meta.env;

export const site = {
  name: "Twixt",
  tagline: "One API for verification codes and transactional email.",
  url: (env.SITE ?? "https://twixt.jacked.dev").replace(/\/$/, ""),
  api: (env.PUBLIC_API_URL ?? "https://api.twixt.jacked.dev").replace(/\/$/, ""),
  dashboard: (env.PUBLIC_DASHBOARD_URL ?? "https://app.twixt.jacked.dev").replace(/\/$/, ""),
  repo: "https://github.com/jackedengineer/twixt",
};

// Who operates Twixt and how to reach them. The privacy policy and terms
// need all of these; until every one is set those pages say they are
// drafts, and `SITE_RELEASE=1 pnpm check` refuses the build.
export const legal = {
  name: env.PUBLIC_LEGAL_NAME as string | undefined,
  address: env.PUBLIC_LEGAL_ADDRESS as string | undefined,
  email: env.PUBLIC_CONTACT_EMAIL as string | undefined,
  courts: env.PUBLIC_LEGAL_COURTS as string | undefined,
  effective: env.PUBLIC_LEGAL_EFFECTIVE as string | undefined,
};
export const legalReady = Object.values(legal).every(Boolean);
