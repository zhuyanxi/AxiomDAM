import { writeFileSync } from "node:fs";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import wails from "@wailsio/runtime/plugins/vite";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

const frontendRoot = fileURLToPath(new URL(".", import.meta.url));
const repositoryRoot = resolve(frontendRoot, "../..");
const webRoot = resolve(repositoryRoot, "web");
const modules = resolve(frontendRoot, "node_modules");

export default defineConfig({
  root: webRoot,
  base: "./",
  define: {
    "import.meta.env.VITE_AXIOMDAM_DESKTOP": JSON.stringify("true"),
  },
  resolve: {
    alias: [
      { find: /^\.\/api$/, replacement: resolve(frontendRoot, "src/desktop-api.ts") },
      { find: /^\.\/App$/, replacement: resolve(frontendRoot, "src/DesktopApp.tsx") },
      { find: /^react$/, replacement: resolve(modules, "react/index.js") },
      { find: "react/jsx-runtime", replacement: resolve(modules, "react/jsx-runtime.js") },
      { find: "react/jsx-dev-runtime", replacement: resolve(modules, "react/jsx-dev-runtime.js") },
      { find: /^react-dom$/, replacement: resolve(modules, "react-dom/index.js") },
      { find: "react-dom/client", replacement: resolve(modules, "react-dom/client.js") },
      { find: "lucide-react", replacement: resolve(modules, "lucide-react") },
      { find: "@fontsource-variable/manrope", replacement: resolve(modules, "@fontsource-variable/manrope/index.css") },
      { find: "@fontsource/ibm-plex-mono/400.css", replacement: resolve(modules, "@fontsource/ibm-plex-mono/400.css") },
    ],
  },
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
    fs: { allow: [repositoryRoot] },
  },
  build: {
    outDir: resolve(frontendRoot, "dist"),
    emptyOutDir: true,
  },
  plugins: [
    react(),
    wails(resolve(frontendRoot, "bindings")),
    {
      name: "preserve-go-embed-placeholder",
      closeBundle() {
        writeFileSync(resolve(frontendRoot, "dist/.keep"), "keep the go:embed directory present in clean checkouts");
      },
    },
  ],
});
