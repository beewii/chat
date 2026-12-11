import { copyFile, mkdir } from "node:fs/promises";

await mkdir(new URL("../assets/vendor/fonts/", import.meta.url), { recursive: true });
await copyFile(
  new URL("../node_modules/htmx.org/dist/htmx.min.js", import.meta.url),
  new URL("../assets/vendor/htmx.min.js", import.meta.url),
);
// Reply streams use the server-sent events extension.
await copyFile(
  new URL("../node_modules/htmx-ext-sse/dist/sse.min.js", import.meta.url),
  new URL("../assets/vendor/htmx-ext-sse.min.js", import.meta.url),
);
// A streamed reply morphs into its next rendering, keeping what it showed.
await copyFile(
  new URL("../node_modules/idiomorph/dist/idiomorph-ext.min.js", import.meta.url),
  new URL("../assets/vendor/htmx-ext-morph.min.js", import.meta.url),
);

// The CSP allows same-origin fonts only, so the interface typefaces are
// served from the application. Latin and Latin Extended cover the French UI.
const fonts = [
  ["schibsted-grotesk", ["normal", "italic"]],
  ["geist-mono", ["normal"]],
];
for (const [family, styles] of fonts) {
  for (const style of styles) {
    for (const subset of ["latin", "latin-ext"]) {
      const file = `${family}-${subset}-wght-${style}.woff2`;
      await copyFile(
        new URL(`../node_modules/@fontsource-variable/${family}/files/${file}`, import.meta.url),
        new URL(`../assets/vendor/fonts/${file}`, import.meta.url),
      );
    }
  }
}
