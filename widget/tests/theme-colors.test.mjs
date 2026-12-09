import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const css = await readFile(new URL("../src/style.css", import.meta.url), "utf8");

function variables(selector) {
  const start = css.indexOf(`${selector} {`);
  assert.notEqual(start, -1, `missing ${selector}`);
  const body = css.slice(start, css.indexOf("}", start));
  return Object.fromEntries([...body.matchAll(/(--[\w-]+):\s*(#[\da-f]{6}|#[\da-f]{3})\s*;/gi)].map(([, name, color]) => [name, color.length === 4 ? color.replace(/[\da-f]/gi, digit => digit + digit) : color]));
}

function luminance(color) {
  const channels = color.slice(1).match(/../g).map(value => parseInt(value, 16) / 255);
  const linear = channels.map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
  return linear[0] * 0.2126 + linear[1] * 0.7152 + linear[2] * 0.0722;
}

test("widget palettes preserve readable text, controls, chart accents, and status chips", () => {
  const light = variables(":root, .widget[data-theme=\"light\"]");
  assert.equal(light["--accent"], "#2563eb");
  assert.equal(light["--purple"], "#7c3aed");
  const dark = variables(".widget[data-theme=\"dark\"], .widget[data-theme=\"emerald\"], .widget[data-theme=\"violet\"]");
  const palettes = [
    light,
    dark,
    { ...dark, ...variables(".widget[data-theme=\"emerald\"]") },
    { ...dark, ...variables(".widget[data-theme=\"violet\"]") },
  ];
  const pairs = [
    ["--text", "--canvas"], ["--text", "--surface"], ["--text", "--soft"],
    ["--muted", "--canvas"], ["--muted", "--surface"], ["--muted", "--soft"],
    ["--accent", "--surface"], ["--accent", "--accent-soft"], ["--on-primary", "--accent"],
    ["--purple", "--surface"], ["--traffic", "--surface"],
    ["--success", "--success-soft"], ["--warning", "--warning-soft"], ["--danger", "--danger-soft"],
    ["--control-border", "--surface"],
  ];

  for (const palette of palettes) for (const [foreground, background] of pairs) {
    assert(palette[foreground] && palette[background], `missing ${foreground} or ${background}`);
    const a = luminance(palette[foreground]);
    const b = luminance(palette[background]);
    const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    const minimum = foreground === "--control-border" ? 3 : 4.5;
    assert(ratio >= minimum, `${foreground} against ${background} is ${ratio.toFixed(2)}:1`);
  }
});
