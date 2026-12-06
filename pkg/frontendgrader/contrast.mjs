/**
 * WCAG 2.2 color parsing, alpha compositing, relative luminance, and contrast ratio.
 */

export function parseColor(input) {
  if (!input || typeof input !== "string") return null;
  const s = input.trim().toLowerCase();
  if (s === "transparent") {
    return { r: 0, g: 0, b: 0, a: 0 };
  }

  // Hex: #rgb, #rgba, #rrggbb, #rrggbbaa
  if (s.startsWith("#")) {
    const hex = s.slice(1);
    if (hex.length === 3 || hex.length === 4) {
      const r = parseInt(hex[0] + hex[0], 16);
      const g = parseInt(hex[1] + hex[1], 16);
      const b = parseInt(hex[2] + hex[2], 16);
      const a = hex.length === 4 ? parseInt(hex[3] + hex[3], 16) / 255 : 1;
      return { r, g, b, a };
    }
    if (hex.length === 6 || hex.length === 8) {
      const r = parseInt(hex.slice(0, 2), 16);
      const g = parseInt(hex.slice(2, 4), 16);
      const b = parseInt(hex.slice(4, 6), 16);
      const a = hex.length === 8 ? parseInt(hex.slice(6, 8), 16) / 255 : 1;
      return { r, g, b, a };
    }
    return null;
  }

  // rgb() / rgba() with comma or space+slash syntax
  const m = s.match(/^rgba?\(\s*([^)]+)\s*\)$/);
  if (m) {
    const parts = m[1].replace(/\//g, " ").split(/[\s,]+/).filter(Boolean);
    if (parts.length < 3) return null;
    const r = Number(parts[0]);
    const g = Number(parts[1]);
    const b = Number(parts[2]);
    const a = parts.length >= 4 ? Number(parts[3]) : 1;
    if ([r, g, b, a].some((n) => Number.isNaN(n))) return null;
    return {
      r: Math.max(0, Math.min(255, r)),
      g: Math.max(0, Math.min(255, g)),
      b: Math.max(0, Math.min(255, b)),
      a: Math.max(0, Math.min(1, a)),
    };
  }

  return null;
}

export function compositeOver(fg, bg) {
  const a = fg.a ?? 1;
  const bgA = bg.a ?? 1;
  const outA = a + bgA * (1 - a);
  if (outA <= 0) return { r: 0, g: 0, b: 0, a: 0 };
  return {
    r: (fg.r * a + bg.r * bgA * (1 - a)) / outA,
    g: (fg.g * a + bg.g * bgA * (1 - a)) / outA,
    b: (fg.b * a + bg.b * bgA * (1 - a)) / outA,
    a: outA,
  };
}

function linearizeChannel(c255) {
  const s = c255 / 255;
  return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
}

export function relativeLuminance({ r, g, b }) {
  return (
    0.2126 * linearizeChannel(r) +
    0.7152 * linearizeChannel(g) +
    0.0722 * linearizeChannel(b)
  );
}

export function contrastRatio(fgInput, bgInput) {
  const fg = typeof fgInput === "string" ? parseColor(fgInput) : fgInput;
  const bg = typeof bgInput === "string" ? parseColor(bgInput) : bgInput;
  if (!fg || !bg) return 0;

  const opaqueBg = bg.a < 1 ? compositeOver(bg, { r: 255, g: 255, b: 255, a: 1 }) : bg;
  const effectiveFg = fg.a < 1 ? compositeOver(fg, opaqueBg) : fg;

  const l1 = relativeLuminance(effectiveFg);
  const l2 = relativeLuminance(opaqueBg);
  const lighter = Math.max(l1, l2);
  const darker = Math.min(l1, l2);
  return (lighter + 0.05) / (darker + 0.05);
}

export function meetsWCAGAA(fgInput, bgInput, { largeText = false, uiComponent = false } = {}) {
  const ratio = contrastRatio(fgInput, bgInput);
  const threshold = largeText || uiComponent ? 3.0 : 4.5;
  return {
    passed: ratio >= threshold,
    ratio: Math.round(ratio * 100) / 100,
    threshold,
  };
}
