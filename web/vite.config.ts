// The board page. `npm run dev` serves it with hot reload on 127.0.0.1:5173 for `zmina ui --vite`, which serves the
// api and the other pages itself and passes the page's own files (and the reload socket) through to here. `npm run
// build` writes the page into internal/ui/static (index.html and app/), where zmina embeds it: go build needs no Node.
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  base: "./",
  publicDir: false,
  server: { host: "127.0.0.1", port: 5173, strictPort: true },
  css: { modules: { generateScopedName: "[name]_[local]_[hash:base64:4]" } },
  build: {
    outDir: "../internal/ui/static",
    emptyOutDir: false,
    assetsDir: "app",
    // Fixed names: zmina serves every file with no-cache, and a rebuild overwrites the files instead of piling up.
    chunkSizeWarningLimit: 1000, // react and xterm, read once from this machine
    rolldownOptions: {
      output: { entryFileNames: "app/board.js", chunkFileNames: "app/[name].js", assetFileNames: "app/[name][extname]" },
    },
  },
});
