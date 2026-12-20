import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config";

export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: "jsdom",
      include: ["src/**/*.test.jsx"],
      // Node 25+ has its own localStorage, which hides jsdom's
      poolOptions: { forks: { execArgv: ["--no-experimental-webstorage"] } },
    },
  }),
);
