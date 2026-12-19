// Colour arithmetic for the token tests and the gallery: OKLCH to sRGB, and
// the WCAG contrast ratio. The tokens are written in OKLCH; WCAG measures
// contrast on sRGB values, so the check converts first.

/** A colour in OKLCH. Lightness is 0 to 1, hue is in degrees. */
export interface Oklch {
  readonly l: number;
  readonly c: number;
  readonly h: number;
}

/** A colour in sRGB. Each channel is 0 to 1 when the colour is in gamut. */
export interface Srgb {
  readonly r: number;
  readonly g: number;
  readonly b: number;
}

function encode(linear: number): number {
  const sign = linear < 0 ? -1 : 1;
  const v = Math.abs(linear);
  return sign * (v <= 0.0031308 ? 12.92 * v : 1.055 * Math.pow(v, 1 / 2.4) - 0.055);
}

/**
 * Converts OKLCH to gamma-encoded sRGB. The result is not clipped, so a
 * channel outside 0 to 1 shows that the colour is outside the sRGB gamut.
 */
export function oklchToSrgb({ l, c, h }: Oklch): Srgb {
  const hr = (h * Math.PI) / 180;
  const a = c * Math.cos(hr);
  const b = c * Math.sin(hr);

  const l3 = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m3 = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s3 = (l - 0.0894841775 * a - 1.291485548 * b) ** 3;

  return {
    r: encode(4.0767416621 * l3 - 3.3077115913 * m3 + 0.2309699292 * s3),
    g: encode(-1.2684380046 * l3 + 2.6097574011 * m3 - 0.3413193965 * s3),
    b: encode(-0.0041960863 * l3 - 0.7034186147 * m3 + 1.707614701 * s3),
  };
}

/** Reports whether every channel is inside 0 to 1, within a rounding margin. */
export function inSrgbGamut(color: Srgb, margin = 0.0005): boolean {
  return [color.r, color.g, color.b].every((v) => v >= -margin && v <= 1 + margin);
}

function toByte(channel: number): number {
  return Math.round(Math.min(1, Math.max(0, channel)) * 255);
}

/** Formats an sRGB colour as a hex string, clipped to the gamut. */
export function srgbToHex(color: Srgb): string {
  return (
    "#" +
    [color.r, color.g, color.b]
      .map((v) => toByte(v).toString(16).padStart(2, "0"))
      .join("")
  );
}

/**
 * Returns the WCAG 2 relative luminance. The colour is rounded to 8 bits per
 * channel first, because that is what a screen shows and what a contrast
 * checker measures.
 */
export function relativeLuminance(color: Srgb): number {
  const linear = (channel: number): number => {
    const v = toByte(channel) / 255;
    return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * linear(color.r) + 0.7152 * linear(color.g) + 0.0722 * linear(color.b);
}

/** Returns the WCAG 2 contrast ratio of two colours, from 1 to 21. */
export function contrastRatio(a: Srgb, b: Srgb): number {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  const lighter = Math.max(la, lb);
  const darker = Math.min(la, lb);
  return (lighter + 0.05) / (darker + 0.05);
}
