import assert from "node:assert/strict";
import test from "node:test";
import { contrastRatio, meetsWCAGAA, parseColor, relativeLuminance } from "./contrast.mjs";

test("parseColor handles hex, rgb, rgba, and transparent", () => {
  assert.deepEqual(parseColor("#fff"), { r: 255, g: 255, b: 255, a: 1 });
  assert.deepEqual(parseColor("#181825"), { r: 24, g: 24, b: 37, a: 1 });
  assert.deepEqual(parseColor("rgb(15, 23, 42)"), { r: 15, g: 23, b: 42, a: 1 });
  assert.deepEqual(parseColor("rgba(255, 255, 255, 0.5)"), { r: 255, g: 255, b: 255, a: 0.5 });
  assert.deepEqual(parseColor("transparent"), { r: 0, g: 0, b: 0, a: 0 });
});

test("relativeLuminance and contrastRatio match WCAG 2.2 anchors", () => {
  assert.equal(relativeLuminance({ r: 0, g: 0, b: 0 }), 0);
  assert.equal(relativeLuminance({ r: 255, g: 255, b: 255 }), 1);
  assert.equal(Math.round(contrastRatio("#000000", "#ffffff")), 21);
  assert.equal(contrastRatio("#ffffff", "#ffffff"), 1);
});

test("meetsWCAGAA enforces 4.5:1 normal text and 3.0:1 large/UI thresholds", () => {
  // Catppuccin Mocha text (#cdd6f4) on mantle (#181825)
  const darkPass = meetsWCAGAA("#cdd6f4", "#181825");
  assert.equal(darkPass.passed, true);
  assert.ok(darkPass.ratio > 10);

  // Low contrast gray on white fails normal text
  const lowFail = meetsWCAGAA("#999999", "#ffffff");
  assert.equal(lowFail.passed, false);

  // Medium gray (#767676 on #ffffff is ~4.54:1; #888888 is ~3.54:1)
  const normalFail = meetsWCAGAA("#888888", "#ffffff");
  assert.equal(normalFail.passed, false);
  const uiPass = meetsWCAGAA("#888888", "#ffffff", { uiComponent: true });
  assert.equal(uiPass.passed, true);
});
