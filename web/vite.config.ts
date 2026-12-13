import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// In development the API runs on :8080 (`mailx serve`); the proxy keeps the
// browser on one origin, so no CORS rules are needed.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      // The API reference is served by the API itself.
      "/docs": "http://localhost:8080",
      "/openapi.json": "http://localhost:8080",
      "/v1": {
        target: "http://localhost:8080",
        // GitHub sends the browser back to /v1/auth/oauth/github/callback.
        // A page load there gets the web app, which then calls the same
        // address with fetch (Accept: application/json) to finish sign-in.
        bypass: (req) =>
          req.url?.startsWith("/v1/auth/oauth/") && req.headers.accept?.includes("text/html") ? "/index.html" : undefined,
      },
    },
  },
});
