/**
 * Places the end-value label of a balance line chart.
 *
 * The DTOs carry the finished SVG path, so the only thing left to choose is
 * where the label sits around the end dot. Looking at `endY` alone fails when
 * the line rises steeply into the end point; the line then runs through the
 * label. This module looks at the line's own points instead.
 */

export interface ChartPoint {
  x: number;
  y: number;
}

export interface EndLabelOptions {
  /** Width of the label in the chart's own coordinates. */
  width: number;
  /** Height of the label box in the chart's own coordinates. */
  height: number;
  /** Default distance from the dot to the box edge nearest the dot, above. */
  aboveGap: number;
  /** Default distance from the dot to the box edge nearest the dot, below. */
  belowGap: number;
  /** Largest distance the box edge may have from the dot above. */
  aboveLimit: number;
  /** Largest distance the box edge may have from the dot below. */
  belowLimit: number;
  /** Gap the moved box keeps from every path segment. */
  gap?: number;
}

export interface EndLabelPlacement {
  /** Side of the dot the label sits on. */
  side: 'above' | 'below';
  /** Distance from the dot to the box edge nearest the dot. */
  offset: number;
}

/** Parses an `M x y L x y …` path into its points. */
export function parseChartPoints(path: string): ChartPoint[] {
  const points: ChartPoint[] = [];
  const matches = path.matchAll(/[ML]\s*(-?\d+(?:\.\d+)?)\s+(-?\d+(?:\.\d+)?)/gu);
  for (const match of matches) {
    const x = Number(match[1]);
    const y = Number(match[2]);
    if (Number.isFinite(x) && Number.isFinite(y)) {
      points.push({ x, y });
    }
  }
  return points;
}

interface SegmentRange {
  lowY: number;
  highY: number;
}

/**
 * The vertical range a segment covers inside the label's horizontal extent, or
 * null when the segment lies completely outside it.
 */
function segmentRange(
  start: ChartPoint,
  end: ChartPoint,
  left: number,
  right: number,
): SegmentRange | null {
  const lowX = Math.max(Math.min(start.x, end.x), left);
  const highX = Math.min(Math.max(start.x, end.x), right);
  if (lowX > highX) {
    return null;
  }

  const yAt = (x: number): number => {
    if (start.x === end.x) {
      return start.y;
    }
    const ratio = (x - start.x) / (end.x - start.x);
    return start.y + ratio * (end.y - start.y);
  };

  const firstY = start.x === end.x ? start.y : yAt(lowX);
  const lastY = start.x === end.x ? end.y : yAt(highX);
  return { lowY: Math.min(firstY, lastY), highY: Math.max(firstY, lastY) };
}

function boxOverlaps(range: SegmentRange, top: number, bottom: number): boolean {
  return range.highY >= top && range.lowY <= bottom;
}

/**
 * Returns where the end-value label belongs around the end dot.
 *
 * The label is drawn to the left of the dot. A side whose default box the line
 * does not touch wins, above first as before. When the line crosses both
 * default boxes, the box moves away from the dot until it keeps `gap` units
 * from every segment over the label's horizontal extent. The side that needs
 * the smaller move and still fits its bounds wins. If neither side fits, the
 * side the line reaches less far into wins, as before.
 */
export function endLabelPlacement(
  points: readonly ChartPoint[],
  endX: number,
  endY: number,
  options: EndLabelOptions,
): EndLabelPlacement {
  const { width, height, aboveGap, belowGap, aboveLimit, belowLimit } = options;
  const gap = options.gap ?? 3;

  if (points.length === 0 || width <= 0) {
    return endY > 100 ? { side: 'above', offset: aboveGap } : { side: 'below', offset: belowGap };
  }

  const left = endX - width;
  const right = endX;
  const aboveTop = endY - aboveGap - height;
  const aboveBottom = endY - aboveGap;
  const belowTop = endY + belowGap;
  const belowBottom = endY + belowGap + height;

  let aboveBlocked = false;
  let belowBlocked = false;
  let aboveReach = 0;
  let belowReach = 0;
  let minLowY = Number.POSITIVE_INFINITY;
  let maxHighY = Number.NEGATIVE_INFINITY;

  for (let index = 1; index < points.length; index += 1) {
    const start = points[index - 1];
    const end = points[index];
    if (start === undefined || end === undefined) {
      continue;
    }
    const range = segmentRange(start, end, left, right);
    if (range === null) {
      continue;
    }
    if (boxOverlaps(range, aboveTop, aboveBottom)) {
      aboveBlocked = true;
    }
    if (boxOverlaps(range, belowTop, belowBottom)) {
      belowBlocked = true;
    }
    minLowY = Math.min(minLowY, range.lowY);
    maxHighY = Math.max(maxHighY, range.highY);
    for (const point of [start, end]) {
      if (point.x >= left && point.x <= right) {
        aboveReach = Math.max(aboveReach, endY - point.y);
        belowReach = Math.max(belowReach, point.y - endY);
      }
    }
  }

  if (!aboveBlocked) {
    return { side: 'above', offset: aboveGap };
  }
  if (!belowBlocked) {
    return { side: 'below', offset: belowGap };
  }

  const aboveNeeded = Number.isFinite(minLowY)
    ? Math.max(aboveGap, endY - minLowY + gap)
    : aboveGap;
  const belowNeeded = Number.isFinite(maxHighY)
    ? Math.max(belowGap, maxHighY + gap - endY)
    : belowGap;

  const aboveFits = aboveNeeded <= aboveLimit;
  const belowFits = belowNeeded <= belowLimit;
  if (aboveFits && belowFits) {
    const aboveMove = aboveNeeded - aboveGap;
    const belowMove = belowNeeded - belowGap;
    return aboveMove <= belowMove
      ? { side: 'above', offset: aboveNeeded }
      : { side: 'below', offset: belowNeeded };
  }
  if (aboveFits) {
    return { side: 'above', offset: aboveNeeded };
  }
  if (belowFits) {
    return { side: 'below', offset: belowNeeded };
  }

  return aboveReach <= belowReach
    ? { side: 'above', offset: aboveGap }
    : { side: 'below', offset: belowGap };
}
