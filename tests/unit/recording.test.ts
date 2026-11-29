import { describe, it, expect } from 'vitest';
import { recordingCsv, recordingFileName, type RecordedRow } from '../../src/obd/recording';

describe('live data recording', () => {
  const rows: RecordedRow[] = [
    { t: 1_000_000, values: { 0x0c: 750, 0x05: 90 } },
    { t: 1_000_500, values: { 0x0c: 1500.25, 0x05: 91, 0x0d: 50 } },
  ];
  it('writes one column per sensor in the shop units, blank when a sensor was not read', () => {
    const csv = recordingCsv(rows, 'imperial', '2016 Land Rover').split('\r\n');
    expect(csv[0]).toMatch(/^# Liftside live data · 2016 Land Rover · recorded .* · 2 rows$/);
    expect(csv[1]).toBe('Time (s),Clock,Coolant temperature (°F),Engine RPM (rpm),Vehicle speed (mph)');
    expect(csv[2].split(',').slice(2)).toEqual(['194', '750', '']);
    expect(csv[3].split(',')[0]).toBe('0.50');
    expect(csv[3].split(',').slice(2)).toEqual(['196', '1500', '31']);
  });
  it('uses metric when the shop does', () => {
    expect(recordingCsv(rows, 'metric').split('\r\n')[1]).toContain('Coolant temperature (°C)');
  });
  it('names files by date and time', () => {
    expect(recordingFileName(new Date(2026, 10, 29, 14, 3, 9).getTime())).toBe('liftside-live-20261129-140309.csv');
  });
});
