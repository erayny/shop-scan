import { describe, it, expect } from 'vitest';
import { analyzeLean } from '../../src/obd/leancheck';
import type { RecordedRow } from '../../src/obd/recording';

const fixtures = import.meta.glob('../fixtures/lean-*.json', { eager: true, import: 'default' }) as Record<string, any>;

describe('lean check (shared fixtures)', () => {
  for (const [f, fx] of Object.entries(fixtures)) {
    it(f.split('/').pop()!, () => {
      const rows: RecordedRow[] = fx.rows.map((r: Record<string, number>, i: number) => {
        const values: Record<number, number> = {};
        for (const [k, v] of Object.entries(r)) values[k === 'rpm' ? 0x0c : parseInt(k, 16)] = v;
        return { t: i * 100, values };
      });
      const res = analyzeLean(rows, fx.diesel, fx.codes);
      expect(res.enough).toBe(true);
      expect(res.findings.filter((x) => x.kind !== 'info').map((x) => x.id).sort()).toEqual([...fx.expect].sort());
      expect(res.codes.map((c) => c.code)).toEqual(fx.codes);
    });
  }
  it('asks for more readings when a phase is missing', () => {
    const rows: RecordedRow[] = Array.from({ length: 10 }, (_, i) => ({ t: i, values: { 0x0c: 750, 0x06: 1, 0x07: 1 } }));
    const res = analyzeLean(rows, false, []);
    expect(res.enough).toBe(false);
    expect(res.findings[0].id).toBe('not-enough');
  });
});
