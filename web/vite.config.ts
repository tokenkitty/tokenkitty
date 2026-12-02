import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  // in development, the Go server (task dev) answers the API
  server: {
    proxy: { "/api": "http://localhost:8080" },
  },
  // built into the Go package that embeds it in the server binary
  build: {
    outDir: "../server/webui/dist",
    emptyOutDir: true,
  },
  test: {
    environment: "node",
  },
});
