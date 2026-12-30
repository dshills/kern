// Generate a static site from this checkout, including the matching Go WASM runtime.
import { execFileSync } from "node:child_process";
import {
  existsSync,
  readFileSync,
  writeFileSync,
  copyFileSync,
  mkdirSync,
} from "node:fs";
import { gzipSync } from "node:zlib";
import { join, resolve } from "node:path";

process.chdir(import.meta.dirname);
mkdirSync(".generated", { recursive: true });
mkdirSync(".astro", { recursive: true });
function copy(path, name = path.split("/").at(-1)) {
  copyFileSync(path, join(".generated", name));
}
for (const file of [
  "bench-compile.svg",
  "bench-edit.svg",
  "bench-runtime.svg",
  "nightline.jpg",
  "nightline.mp4",
  "kray.png",
  "kinetic-knot.png",
]) {
  copy("../docs/images/" + file);
}
for (const file of ["kern-logo-dark.svg", "kern-mark-dark.svg"])
  copy("../docs/brand/" + file);
copy("checker/worker.js");
const goroot = execFileSync("go", ["env", "GOROOT"], {
  encoding: "utf8",
}).trim();
copy(join(goroot, "lib/wasm/wasm_exec.js"));
copy(
  join(goroot, existsSync(join(goroot, "LICENSE")) ? "LICENSE" : "../LICENSE"),
  "go-license.txt",
);
execFileSync(
  "go",
  [
    "build",
    "-buildvcs=false",
    "-trimpath",
    "-ldflags=-s -w",
    "-o",
    ".astro/check.wasm",
    "./checker",
  ],
  { stdio: "inherit", env: { ...process.env, GOOS: "js", GOARCH: "wasm" } },
);
writeFileSync(
  ".generated/checker.bin",
  gzipSync(readFileSync(".astro/check.wasm"), { level: 9 }),
);
// Both browser demos use the same prebuilt reference driver.
const KERN = process.env.KERN || resolve(".astro/kern");
if (!process.env.KERN)
  execFileSync("go", ["build", "-buildvcs=false", "-o", KERN, "./cmd/kern"], {
    cwd: "..",
    stdio: "inherit",
  });
const options = { stdio: "inherit", env: { ...process.env, KERN } };
execFileSync(
  process.execPath,
  ["../examples/web-graphics/nightline/build.mjs"],
  options,
);
execFileSync(
  process.execPath,
  ["../examples/web-graphics/build-scenes.mjs", "--out", ".astro/scenes"],
  options,
);
copy(".astro/scenes/sculpture.html", "knot.html");
copy("../dist/nightline/index.html", "nightline.html");
copy("../LICENSE", "kern-license.txt");
copy(
  "node_modules/@fontsource-variable/manrope/LICENSE",
  "manrope-license.txt",
);
copy("node_modules/@fontsource/ibm-plex-mono/LICENSE", "plex-license.txt");
writeFileSync(
  ".generated/robots.txt",
  "User-agent: *\nAllow: /\nSitemap: https://kernlang.org/sitemap.xml\n",
);
