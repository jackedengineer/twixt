// Serves the API contract itself, so an agent can read the exact shape of
// every request and response. It is the file the server is tested against.
import type { APIRoute } from "astro";
import contract from "../../../api/openapi.yaml?raw";

export const GET: APIRoute = () => new Response(contract, { headers: { "Content-Type": "application/yaml; charset=utf-8" } });
