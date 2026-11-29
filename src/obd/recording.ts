// Live data recording: one row per sweep over the chosen sensors, written as CSV
// that opens in Excel or Google Sheets.
import { displayValue, formatNumber, pidDef, type Units } from './decode';

export interface RecordedRow { t: number; values: Record<number, number> } // metric values

export function recordingCsv(rows: RecordedRow[], units: Units, vehicle = ''): string {
  const pids = [...new Set(rows.flatMap((r) => Object.keys(r.values).map(Number)))].filter((p) => pidDef(p));
  const start = rows[0]?.t ?? Date.now();
  const head = ['Time (s)', 'Clock', ...pids.map((p) => {
    const def = pidDef(p)!;
    return `${def.name} (${displayValue(def, 0, units).unit})`;
  })];
  const esc = (s: string) => (/[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s);
  const lines = [head.map(esc).join(',')];
  for (const r of rows) {
    const cells = [((r.t - start) / 1000).toFixed(2), new Date(r.t).toLocaleTimeString()];
    for (const p of pids) {
      const v = r.values[p];
      if (v === undefined) { cells.push(''); continue; }
      const d = displayValue(pidDef(p)!, v, units);
      cells.push(formatNumber(d.value, d.unit));
    }
    lines.push(cells.map(esc).join(','));
  }
  const meta = `# Liftside live data${vehicle ? ` · ${vehicle}` : ''} · recorded ${new Date(start).toLocaleString()} · ${rows.length} rows`;
  return [meta, ...lines].join('\r\n') + '\r\n';
}

export function recordingFileName(t = Date.now()): string {
  const d = new Date(t);
  const p = (n: number) => String(n).padStart(2, '0');
  return `liftside-live-${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}${p(d.getSeconds())}.csv`;
}
