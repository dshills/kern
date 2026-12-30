import { defineConfig } from "astro/config";
export default defineConfig({
  site: "https://kernlang.org",
  publicDir: ".generated",
  devToolbar: { enabled: false },
});
