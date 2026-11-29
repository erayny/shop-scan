import { describe, it, expect } from 'vitest';
import { gaugeAngle, ticks } from '../../src/ui/viz';

describe('gauge maths', () => {
  it('maps values onto the 240° dial and clamps', () => {
    expect(gaugeAngle(0, 0, 100)).toBe(-120);
    expect(gaugeAngle(50, 0, 100)).toBe(0);
    expect(gaugeAngle(100, 0, 100)).toBe(120);
    expect(gaugeAngle(150, 0, 100)).toBe(120);
    expect(gaugeAngle(-5, 0, 100)).toBe(-120);
  });
  it('picks round tick values', () => {
    expect(ticks(0, 7000)).toEqual([0, 1000, 2000, 3000, 4000, 5000, 6000, 7000]);
    expect(ticks(-40, 266)).toEqual([0, 50, 100, 150, 200, 250]);
    expect(ticks(10, 16)).toEqual([10, 11, 12, 13, 14, 15, 16]);
    expect(ticks(0, 29000).length).toBeLessThanOrEqual(7);
  });
});
