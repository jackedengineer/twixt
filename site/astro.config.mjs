import starlight from "@astrojs/starlight";
import { defineConfig } from "astro/config";
import starlightOpenAPI, { openAPISidebarGroups } from "starlight-openapi";

// The public site: a landing page at /, guides under /docs, and an API
// reference generated from the same contract the server is tested against.
export default defineConfig({
  site: process.env.SITE_URL ?? "https://twixt.jacked.dev",
  // Every asset is a file. Vite would otherwise fold small ones into the
  // stylesheet as data: addresses, and the site's content policy allows
  // fonts only from the site itself, so a small font file would be refused.
  vite: { build: { assetsInlineLimit: 0 } },
  integrations: [
    starlight({
      title: "Twixt",
      description: "Documentation for Twixt: verification codes and transactional email through one API.",
      favicon: "/favicon.svg",
      customCss: ["./src/styles/starlight.css"],
      // Code sits on ink in both themes, as it does on the landing page.
      expressiveCode: {
        themes: ["github-dark"],
        styleOverrides: {
          borderRadius: "12px",
          borderColor: "#232b45",
          codeBackground: "#0b1020",
          codeFontSize: "0.84rem",
          frames: {
            frameBoxShadowCssValue: "none",
            editorBackground: "#0b1020",
            editorTabBarBackground: "#0b1020",
            editorActiveTabBackground: "#0b1020",
            editorTabBarBorderBottomColor: "#232b45",
            terminalBackground: "#0b1020",
            terminalTitlebarBackground: "#0b1020",
            terminalTitlebarBorderBottomColor: "#232b45",
          },
        },
      },
      social: [{ icon: "github", label: "GitHub", href: "https://github.com/jackedengineer/twixt" }],
      credits: false,
      components: {
        Head: "./src/components/docs/Head.astro",
        PageTitle: "./src/components/docs/PageTitle.astro",
        ThemeProvider: "./src/components/docs/ThemeProvider.astro",
        ThemeSelect: "./src/components/docs/ThemeSelect.astro",
      },
      plugins: [
        starlightOpenAPI([
          {
            base: "docs/api",
            schema: "../api/openapi.yaml",
            sidebar: { label: "API reference", operations: { badges: true } },
          },
        ]),
      ],
      sidebar: [
        {
          label: "Start here",
          items: [
            { label: "Overview", slug: "docs" },
            { label: "Quickstart", slug: "docs/quickstart" },
            { label: "For coding agents", slug: "docs/agents" },
          ],
        },
        {
          label: "Guides",
          items: [
            { label: "Verification", slug: "docs/guides/verification" },
            { label: "Email", slug: "docs/guides/email" },
            { label: "Webhooks", slug: "docs/guides/webhooks" },
            { label: "Test mode", slug: "docs/guides/test-mode" },
            { label: "Going live", slug: "docs/guides/going-live" },
          ],
        },
        {
          label: "Reference",
          items: [
            { label: "Errors", link: "/docs/errors/" },
            { label: "Limits and conventions", slug: "docs/reference/limits" },
          ],
        },
        ...openAPISidebarGroups,
      ],
    }),
  ],
});
