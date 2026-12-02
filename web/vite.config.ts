import { defineConfig, type PluginOption } from "vite";
import react from "@vitejs/plugin-react";

const backend = "http://127.0.0.1:8080";

export default defineConfig(async ({ mode }) => {
  // `pnpm dev:mock` serves a fake API from web/mock instead of proxying to the
  // Go server. It is loaded only in that mode and only by the dev server.
  const mock = mode === "mock";
  const plugins: PluginOption[] = [react()];
  if (mock) plugins.push((await import("./mock/plugin.ts")).mockApi());

  return {
    plugins,
    build: { outDir: "dist", emptyOutDir: true },
    server: {
      // No changeOrigin: the backend requires Origin and Host to match.
      proxy: mock
        ? undefined
        : {
            "/api": { target: backend },
            "/stream": { target: backend },
          },
    },
  };
});
