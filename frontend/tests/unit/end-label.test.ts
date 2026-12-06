import { describe, expect, it } from 'vitest';
import {
  endLabelPlacement,
  parseChartPoints,
  type ChartPoint,
} from '../../src/lib/charts/endLabel';

interface DefaultBoxes {
  width: number;
  aboveTop: number;
  aboveBottom: number;
  belowTop: number;
  belowBottom: number;
}

const unlimited = { above: 1000, below: 1000 };

function place(
  points: readonly ChartPoint[],
  endX: number,
  endY: number,
  boxes: DefaultBoxes,
  limits = unlimited,
) {
  return endLabelPlacement(points, endX, endY, {
    width: boxes.width,
    height: boxes.aboveBottom - boxes.aboveTop,
    aboveGap: endY - boxes.aboveBottom,
    belowGap: boxes.belowTop - endY,
    aboveLimit: limits.above,
    belowLimit: limits.below,
  });
}

/**
 * The vertical gap between a box and one segment inside the box's horizontal
 * extent, or null when the segment does not reach that extent.
 */
function segmentGap(
  start: ChartPoint,
  end: ChartPoint,
  left: number,
  right: number,
  top: number,
  bottom: number,
): number | null {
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
  const lowY = Math.min(firstY, lastY);
  const highY = Math.max(firstY, lastY);
  if (bottom < lowY) {
    return lowY - bottom;
  }
  if (top > highY) {
    return top - highY;
  }
  return 0;
}

describe('chart end label', () => {
  it('parses the M/L path the DTOs carry', () => {
    expect(parseChartPoints('M 0.00 180.00 L 40.00 180.00 L 100.00 40.00')).toEqual([
      { x: 0, y: 180 },
      { x: 40, y: 180 },
      { x: 100, y: 40 },
    ]);
    expect(parseChartPoints('')).toEqual([]);
  });

  it('puts the label above a steep rise into the end point', () => {
    const points = [
      { x: 0, y: 180 },
      { x: 40, y: 180 },
      { x: 100, y: 40 },
    ];
    expect(
      place(points, 100, 40, {
        width: 80,
        aboveTop: 16,
        aboveBottom: 34,
        belowTop: 46,
        belowBottom: 64,
      }).side,
    ).toBe('above');
  });

  it('keeps the label above a flat line', () => {
    const points = [
      { x: 0, y: 100 },
      { x: 100, y: 100 },
    ];
    expect(
      place(points, 100, 100, {
        width: 80,
        aboveTop: 76,
        aboveBottom: 94,
        belowTop: 106,
        belowBottom: 124,
      }).side,
    ).toBe('above');
  });

  it('puts the label below a line that dips into the end point from above', () => {
    const points = [
      { x: 0, y: 40 },
      { x: 40, y: 40 },
      { x: 100, y: 100 },
    ];
    expect(
      place(points, 100, 100, {
        width: 80,
        aboveTop: 76,
        aboveBottom: 94,
        belowTop: 106,
        belowBottom: 124,
      }).side,
    ).toBe('below');
  });

  it('ignores parts of the line left of the label box', () => {
    const points = [
      { x: 0, y: 40 },
      { x: 59, y: 40 },
      { x: 59, y: 100 },
      { x: 100, y: 100 },
    ];
    // The line above the end dot is outside the label's horizontal extent.
    expect(
      place(points, 100, 100, {
        width: 40,
        aboveTop: 76,
        aboveBottom: 94,
        belowTop: 106,
        belowBottom: 124,
      }).side,
    ).toBe('above');
  });

  it('moves the accounts-detail label until the line clears it', () => {
    const points = parseChartPoints(
      'M 0.00 194.00 L 53.85 194.00 L 107.69 194.00 L 161.54 194.00 L 215.38 194.00 ' +
        'L 269.23 194.00 L 323.08 194.00 L 376.92 83.16 L 430.77 83.16 L 484.62 87.40 ' +
        'L 538.46 87.40 L 592.31 87.40 L 646.15 6.00 L 700.00 9.04',
    );
    const endX = 694;
    const endY = 9.043902777777776;
    const ascent = 14;
    const descent = 4;
    const aboveY = Math.max(14, endY - 8);
    const belowY = Math.min(194, endY + 20);

    const placement = place(
      points,
      endX,
      endY,
      {
        width: 67.5,
        aboveTop: aboveY - ascent,
        aboveBottom: aboveY + descent,
        belowTop: belowY - ascent,
        belowBottom: belowY + descent,
      },
      {
        above: endY - 14 - descent,
        below: 194 - ascent - endY,
      },
    );

    expect(placement.side).toBe('below');
    const baseline =
      placement.side === 'above'
        ? endY - placement.offset - descent
        : endY + placement.offset + ascent;
    expect(baseline).toBeGreaterThanOrEqual(14);
    expect(baseline).toBeLessThanOrEqual(194);

    const top = baseline - ascent;
    const bottom = baseline + descent;
    for (let index = 1; index < points.length; index += 1) {
      const start = points[index - 1];
      const end = points[index];
      if (start === undefined || end === undefined) {
        continue;
      }
      const distance = segmentGap(start, end, endX - 67.5, endX, top, bottom);
      if (distance === null) {
        continue;
      }
      expect(distance, `segment ${index} crosses the label box`).toBeGreaterThanOrEqual(3 - 1e-9);
    }
  });

  it('falls back when neither side can clear the line inside its bounds', () => {
    const points = [
      { x: 0, y: 100 },
      { x: 60, y: 0 },
      { x: 60, y: 150 },
      { x: 100, y: 100 },
    ];
    const placement = place(
      points,
      100,
      100,
      {
        width: 80,
        aboveTop: 76,
        aboveBottom: 94,
        belowTop: 106,
        belowBottom: 124,
      },
      { above: 20, below: 20 },
    );
    // Above needs 103 units and below 53; neither fits. The line reaches less
    // far below the dot, so the label stays on its default below position.
    expect(placement).toEqual({ side: 'below', offset: 6 });
  });
});
