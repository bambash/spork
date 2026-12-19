// The grid and the stroke of every icon (docs/brand.md 3.4). The spinner and
// the pilot light are drawn on the same grid, with the same stroke.

/** The side of the grid that every icon is drawn on, in CSS pixels. */
export const ICON_GRID = 20;

/** The stroke of every icon on screen, in CSS pixels. */
export const ICON_STROKE = 1.5;

/**
 * Returns the stroke width, in units of the grid, for an icon of a size.
 *
 * An icon smaller than the grid keeps its stroke at `ICON_STROKE` on screen:
 * a line that thins with the drawing breaks up at 14 and 16 pixels. A larger
 * icon scales its stroke with the drawing.
 */
export function iconStroke(size: number): number {
  if (!(size > 0) || size >= ICON_GRID) {
    return ICON_STROKE;
  }
  return Math.round(((ICON_STROKE * ICON_GRID) / size) * 1000) / 1000;
}
