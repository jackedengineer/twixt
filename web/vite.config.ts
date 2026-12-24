import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// In development the API is proxied under the same origin as the app, so the
// session cookie is first-party and no CORS is involved. The app's own
// routes never start with /dashboard.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: { "/dashboard": { target: process.env.TWIXT_API_URL ?? "http://localhost:8080", changeOrigin: false } },
  },
});
