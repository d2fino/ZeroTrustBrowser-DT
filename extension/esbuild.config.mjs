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
  define: {
    // Baked in at build time so the extension can point at a per-environment
    // broker (kind port-forward vs. an EKS LoadBalancer) without a runtime
    // config fetch. Defaults to localhost so `make build-extension` with no
    // env var set stays backwards-compatible with the kind quickstart.
    __BROKER_BASE_URL__: JSON.stringify(process.env.BROKER_BASE_URL || "http://localhost:8090"),
  },
});

cpSync("manifest.json", "dist/manifest.json");
cpSync("src/client/client.html", "dist/client.html");
cpSync("src/options/options.html", "dist/options.html");
