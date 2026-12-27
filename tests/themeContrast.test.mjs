import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const CSS_PATH = path.join(ROOT, 'src', 'app.css');

function extractTokens(block) {
  const tokens = {};
  for (const match of block.matchAll(/--([\w-]+):\s*(#[0-9a-fA-F]{6})\s*;/g)) {
    tokens[match[1]] = match[2];
  }
  return tokens;
}

function readThemeTokens() {
  const css = fs.readFileSync(CSS_PATH, 'utf8');
  const darkMatch = css.match(/@media \(prefers-color-scheme: dark\)\s*{\s*:root\s*{([^}]*)}/);
  assert.ok(darkMatch, 'Expected a dark-mode :root block in src/app.css');
  const lightCss = css.replace(/@media \(prefers-color-scheme: dark\)\s*{[\s\S]*$/, '');
  const lightMatch = lightCss.match(/:root\s*{([^}]*)}/);
  assert.ok(lightMatch, 'Expected a light-mode :root block in src/app.css');
  return {
    light: extractTokens(lightMatch[1]),
    dark: extractTokens(darkMatch[1]),
  };
}

function relativeLuminance(hex) {
  const channels = [1, 3, 5].map((start) => parseInt(hex.slice(start, start + 2), 16) / 255);
  const linear = channels.map((value) =>
    value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  );
  return 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2];
}

function contrastRatio(foreground, background) {
  const [lighter, darker] = [relativeLuminance(foreground), relativeLuminance(background)].sort(
    (a, b) => b - a
  );
  return (lighter + 0.05) / (darker + 0.05);
}

function assertContrast(tokens, foregroundToken, backgroundToken, minimum = 4.5) {
  const foreground = tokens[foregroundToken];
  const background = tokens[backgroundToken];
  assert.ok(foreground, `Missing --${foregroundToken}`);
  assert.ok(background, `Missing --${backgroundToken}`);
  const ratio = contrastRatio(foreground, background);
  assert.ok(
    ratio >= minimum,
    `--${foregroundToken} (${foreground}) on --${backgroundToken} (${background}) is ${ratio.toFixed(2)}:1, expected >= ${minimum}:1`
  );
}

function svelteFiles(dir) {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) return svelteFiles(full);
    return entry.name.endsWith('.svelte') ? [full] : [];
  });
}

test('brand button contrast tokens meet WCAG AA (4.5:1) in default and dark themes', () => {
  const { light, dark } = readThemeTokens();

  assertContrast(light, 'brand-primary-contrast', 'brand-primary');
  assertContrast(light, 'brand-primary-contrast', 'brand-primary-hover');
  assertContrast(light, 'brand-primary-contrast', 'color-price-rise');

  assertContrast(dark, 'brand-primary-contrast', 'brand-primary');
  assertContrast(dark, 'brand-primary-contrast', 'brand-primary-hover');
  assertContrast(dark, 'brand-cta-contrast', 'brand-cta');
  assertContrast(dark, 'brand-cta-contrast', 'brand-cta-hover');
  assertContrast(dark, 'brand-primary-contrast', 'color-price-rise');
});

test('components use contrast tokens instead of hardcoded white on brand backgrounds', () => {
  const violations = [];

  for (const file of svelteFiles(path.join(ROOT, 'src'))) {
    const source = fs.readFileSync(file, 'utf8');
    for (const styleMatch of source.matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)) {
      const style = styleMatch[1];
      for (const ruleMatch of style.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
        const selector = ruleMatch[1].trim().replace(/\s+/g, ' ');
        const body = ruleMatch[2];
        const background = body.match(
          /background(?:-color)?\s*:\s*var\(--brand-(primary|cta)(?:-hover)?\)/
        );
        if (!background) continue;
        const color = body.match(/(?:^|;|\s)color\s*:\s*([^;]+);/);
        if (!color) continue;
        const expected = `var(--brand-${background[1]}-contrast)`;
        if (!color[1].includes(expected)) {
          violations.push(`${path.relative(ROOT, file)} :: ${selector} uses ${color[1].trim()} instead of ${expected}`);
        }
      }
    }
  }

  assert.deepEqual(violations, []);
});
