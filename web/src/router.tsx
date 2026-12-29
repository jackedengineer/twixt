import { Navigate, createBrowserRouter, useRouteError } from "react-router";
import { Button } from "./components/ui";
import { useSession } from "./lib/session";
import { Admin } from "./routes/admin";
import { ApiKeys } from "./routes/api-keys";
import { EmailDetail } from "./routes/email-detail";
import { Layout } from "./routes/layout";
import { Messages } from "./routes/messages";
import { Quickstart } from "./routes/quickstart";
import { SignIn } from "./routes/sign-in";
import { VerificationDetail } from "./routes/verification-detail";
import { Domains } from "./routes/domains";
import { Suppressions } from "./routes/suppressions";
import { Wallet } from "./routes/wallet";
import { Webhooks } from "./routes/webhooks";

/** Sends a signed-in person to their first project, in test mode. */
function Home() {
  const { data: session, isPending } = useSession();
  if (isPending) return null;
  const first = session?.projects[0];
  if (!session || !first) return <Navigate to="/sign-in" replace />;
  return <Navigate to={`/p/${first.id}/test/quickstart`} replace />;
}

/**
 * Shown when a screen throws while rendering. Without it the router shows
 * its own developer-facing error page. The error goes to the console for
 * whoever is debugging; the person using the dashboard gets a way out.
 */
function Broken() {
  const error = useRouteError();
  console.error(error);
  return (
    <main className="grid min-h-dvh place-items-center px-6">
      <title>Something went wrong · Twixt</title>
      <div className="w-full max-w-[380px]" role="alert">
        <h1 className="text-[20px] leading-7 font-semibold tracking-[-0.01em]">This screen could not be shown</h1>
        <p className="mt-2 text-muted">
          Something went wrong in the dashboard itself. Your account, messages and money are not affected. Reloading usually fixes it.
        </p>
        <div className="mt-5 flex gap-2">
          <Button variant="primary" onClick={() => window.location.reload()}>
            Reload
          </Button>
          <Button onClick={() => window.location.assign("/")}>Go to the dashboard</Button>
        </div>
      </div>
    </main>
  );
}

export const router = createBrowserRouter([
  {
    // One parent so an error in any screen is caught by the same element.
    errorElement: <Broken />,
    children: [
      { path: "/", element: <Home /> },
      { path: "/sign-in", element: <SignIn /> },
      { path: "/admin", element: <Admin /> },
      {
        path: "/p/:projectId/:mode",
        element: <Layout />,
        children: [
          { index: true, element: <Navigate to="quickstart" replace /> },
          { path: "quickstart", element: <Quickstart /> },
          { path: "messages", element: <Messages /> },
          { path: "messages/verifications/:id", element: <VerificationDetail /> },
          { path: "messages/emails/:id", element: <EmailDetail /> },
          { path: "api-keys", element: <ApiKeys /> },
          { path: "domains", element: <Domains /> },
          { path: "suppressions", element: <Suppressions /> },
          { path: "webhooks", element: <Webhooks /> },
          { path: "wallet", element: <Wallet /> },
        ],
      },
      { path: "*", element: <Navigate to="/" replace /> },
    ],
  },
]);
