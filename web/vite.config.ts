import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  server: {
    // Kinoria server targeted by /api: 8080 by default, KINORIA_API for another one (e.g. test instance on 8081).
    proxy: { "/api": { target: process.env.KINORIA_API ?? "http://localhost:8080", xfwd: true } },
  },
});
