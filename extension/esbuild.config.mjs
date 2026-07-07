// extension/esbuild.config.mjs
import { build } from "esbuild";
import { cpSync, mkdirSync } from "node:fs";

mkdirSync("dist", { recursive: true });

await build({
  entryPoints: {
    background: "src/background/index.ts",
    client: "src/client/index.ts",
    options: "src/options/index.ts",
  },
  bundle: true,
  outdir: "dist",
  format: "esm",
  target: "chrome120",
  sourcemap: true,
});

cpSync("manifest.json", "dist/manifest.json");
cpSync("src/client/client.html", "dist/client.html");
cpSync("src/options/options.html", "dist/options.html");
