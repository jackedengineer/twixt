import { randomUUID } from "node:crypto";
import { type APIRequestContext, type Page, test as base, expect } from "@playwright/test";

export const API_URL = "http://localhost:8080";

export interface Account {
  email: string;
  projectId: string;
  /** The dashboard path of a screen, e.g. path("test", "messages"). */
  path: (mode: "test" | "live", screen: string) => string;
  /** Creates an API key through the dashboard's own API and returns the secret. */
  createKey: (mode: "test" | "live", name?: string) => Promise<string>;
}

/** The one address the test API lets use the admin screens. */
export const OPERATOR = "operator@twixt.test";

/** Signs the page's browser in, as a new user with a new, empty project unless an address is given. */
export async function signIn(page: Page, email = `e2e-${randomUUID()}@twixt.test`): Promise<Account> {
  const origin = { Origin: "http://localhost:5173" };
  const res = await page.request.post("/dashboard/session/dev", { data: { email }, headers: origin });
  expect(res.status(), "development sign-in").toBe(201);
  const projectId: string = (await res.json()).projects[0].id;
  return {
    email,
    projectId,
    path: (mode, screen) => `/p/${projectId}/${mode}/${screen}`,
    createKey: async (mode, name = "E2E server") => {
      const made = await page.request.post(`/dashboard/projects/${projectId}/${mode}/api_keys`, { data: { name }, headers: origin });
      expect(made.status(), "key creation").toBe(201);
      return (await made.json()).secret;
    },
  };
}

/** Calls the public API as a customer's server would. */
export function callApi(request: APIRequestContext, key: string, path: string, data?: unknown) {
  return request.post(`${API_URL}${path}`, { data: data ?? {}, headers: { Authorization: `Bearer ${key}` } });
}

export const test = base.extend<{ account: Account }>({
  account: async ({ page }, use) => {
    await use(await signIn(page));
  },
});

export { expect };
