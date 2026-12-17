import { defineConfig } from "vitest/config";
import solid from "@solidjs/vite-plugin";
export default defineConfig({
  plugins: [solid()],
  build: { outDir: "static/dist" },
  test: {
    setupFiles: ["./src/testSetup.ts"],
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}"],
  },
});
