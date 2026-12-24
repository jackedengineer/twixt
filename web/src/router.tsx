import { Navigate, createBrowserRouter } from "react-router";
import { useSession } from "./lib/session";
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

export const router = createBrowserRouter([
  { path: "/", element: <Home /> },
  { path: "/sign-in", element: <SignIn /> },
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
]);
