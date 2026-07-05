import { defineConfig } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";

export default defineConfig({
  plugins: [svelte()],
  server: {
    port: 5183,
    proxy: {
      "/api": { target: "http://localhost:8110", changeOrigin: true },
      "/ws": { target: "ws://localhost:8110", ws: true },
    },
  },
  build: { sourcemap: true },
});
