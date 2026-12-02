import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const backend = "http://127.0.0.1:8080";

export default defineConfig({
  plugins: [react()],
  build: { outDir: "dist", emptyOutDir: true },
  server: {
    // No changeOrigin: the backend requires Origin and Host to match.
    proxy: {
      "/api": { target: backend },
      "/stream": { target: backend },
    },
  },
});
