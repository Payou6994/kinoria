import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  server: {
    // Serveur Kinoria visé par /api : 8080 par défaut, KINORIA_API pour un autre (ex. instance de test sur 8081).
    proxy: { "/api": { target: process.env.KINORIA_API ?? "http://localhost:8080", xfwd: true } },
  },
});
