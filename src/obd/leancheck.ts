// Lean check: compares readings at idle and at ~2,500 rpm and says which
// pattern the data suggests. It never claims a definite cause. The same rules
// are implemented in bridge/leancheck.go; both are tested against
// tests/fixtures/lean-*.json.
import type { RecordedRow } from './recording';

export const LEAN_PIDS_PETROL = [0x0c, 0x06, 0x07, 0x08, 0x09, 0x10, 0x0b];
export const LEAN_PIDS_DIESEL = [0x0c, 0x23, 0x2c, 0x2d, 0x34, 0x10, 0x0b];
export const MIN_SAMPLES = 8;
export const IDLE_RPM: [number, number] = [450, 1100];
export const CRUISE_RPM: [number, number] = [1800, 3200];

export const LEAN_CODES: Record<string, string> = {
  P0171: 'Lean, bank 1', P0174: 'Lean, bank 2',
  P2187: 'Lean at idle, bank 1 (often an air leak)', P2189: 'Lean at idle, bank 2 (often an air leak)',
  P2195: 'Front oxygen sensor stuck lean, bank 1', P2197: 'Front oxygen sensor stuck lean, bank 2',
  P0087: 'Fuel rail pressure too low (fuel supply)', P0191: 'Fuel rail pressure sensor range',
  P0101: 'Airflow (MAF) sensor reading out of range', P0299: 'Turbo underboost',
  P0401: 'EGR flow too low', P0402: 'EGR flow too high',
};

export type Phase = 'idle' | 'cruise' | 'other';
export const phaseOf = (rpm: number | undefined): Phase =>
  rpm === undefined ? 'other' : rpm >= IDLE_RPM[0] && rpm <= IDLE_RPM[1] ? 'idle' : rpm >= CRUISE_RPM[0] && rpm <= CRUISE_RPM[1] ? 'cruise' : 'other';

export interface Finding { id: string; kind: 'suggests' | 'normal' | 'info'; title: string; detail: string; next?: string }
export interface PhaseStats { n: number; mean: Record<number, number>; cv: Record<number, number> }
export interface LeanResult {
  fuel: 'petrol' | 'diesel';
  idle: PhaseStats; cruise: PhaseStats;
  enough: boolean;
  findings: Finding[];
  codes: { code: string; hint: string }[];
  missing: number[];
}

function stats(rows: RecordedRow[]): PhaseStats {
  const keys = new Set(rows.flatMap((r) => Object.keys(r.values).map(Number)));
  const mean: Record<number, number> = {};
  const cv: Record<number, number> = {};
  for (const k of keys) {
    const v = rows.map((r) => r.values[k]).filter((x): x is number => x !== undefined);
    if (!v.length) continue;
    const m = v.reduce((a, b) => a + b, 0) / v.length;
    const sd = Math.sqrt(v.reduce((a, b) => a + (b - m) ** 2, 0) / v.length);
    mean[k] = m;
    cv[k] = m ? sd / Math.abs(m) : 0;
  }
  return { n: rows.length, mean, cv };
}

const pct = (n: number) => `${n >= 0 ? '+' : ''}${n.toFixed(1)}%`;

export function analyzeLean(rows: RecordedRow[], diesel: boolean, codes: string[]): LeanResult {
  const idle = stats(rows.filter((r) => phaseOf(r.values[0x0c]) === 'idle'));
  const cruise = stats(rows.filter((r) => phaseOf(r.values[0x0c]) === 'cruise'));
  const enough = idle.n >= MIN_SAMPLES && cruise.n >= MIN_SAMPLES;
  const wanted = diesel ? LEAN_PIDS_DIESEL : LEAN_PIDS_PETROL;
  const seen = new Set(rows.flatMap((r) => Object.keys(r.values).map(Number)));
  const missing = wanted.filter((p) => !seen.has(p) && p !== 0x08 && p !== 0x09);
  const findings: Finding[] = [];
  const has = (p: number) => idle.mean[p] !== undefined && cruise.mean[p] !== undefined;

  if (!enough) {
    findings.push({
      id: 'not-enough', kind: 'info', title: 'Not enough readings yet',
      detail: `Need at least ${MIN_SAMPLES} readings at idle (${IDLE_RPM[0]}–${IDLE_RPM[1]} rpm) and at ${CRUISE_RPM[0]}–${CRUISE_RPM[1]} rpm. Got ${idle.n} and ${cruise.n}.`,
      next: 'Run the check again: idle first, then hold about 2,500 rpm.',
    });
  } else if (!diesel) {
    if (has(0x06) && has(0x07)) {
      const ti = idle.mean[0x06] + idle.mean[0x07];
      const tc = cruise.mean[0x06] + cruise.mean[0x07];
      const nums = `Total fuel trim bank 1: ${pct(ti)} at idle, ${pct(tc)} at 2,500 rpm.`;
      if (ti >= 10 && tc <= ti - 6) {
        findings.push({ id: 'lean-at-idle', kind: 'suggests', title: 'Lean at idle, better at higher rpm',
          detail: `${nums} A lean condition that shrinks as airflow rises suggests unmetered air: an intake or vacuum leak, or a PCV / oil separator fault.`,
          next: 'Smoke-test the intake; check the PCV (oil cap test at idle); inspect hoses after the airflow sensor.' });
      } else if (ti >= 10 && tc >= ti + 6) {
        findings.push({ id: 'lean-under-load', kind: 'suggests', title: 'Lean gets worse with load',
          detail: `${nums} This suggests fuel supply that can't keep up (pump, filter, pressure regulator) or, on a turbo engine, a boost leak.`,
          next: 'Test fuel pressure under load; boost-leak test on turbo engines.' });
      } else if (ti >= 10 && tc >= 10) {
        findings.push({ id: 'lean-everywhere', kind: 'suggests', title: 'Lean at idle and at 2,500 rpm',
          detail: `${nums} Lean by about the same amount at all speeds suggests the airflow (MAF) sensor reading low or low fuel pressure.`,
          next: 'Check airflow (g/s) against spec, clean or test the MAF, test fuel pressure.' });
      } else if (Math.abs(ti) < 10 && Math.abs(tc) < 10) {
        findings.push({ id: 'trims-normal', kind: 'normal', title: 'Fuel trims normal right now',
          detail: `${nums} The engine is not running lean at the moment. The fault may be intermittent or only under other conditions (cold start, hard acceleration).`,
          next: 'Check the freeze frame for the conditions when the code was set; road-test while recording.' });
      }
      if (has(0x08) && has(0x09)) {
        const bi = idle.mean[0x08] + idle.mean[0x09];
        if (ti >= 10 && bi < 5) {
          findings.push({ id: 'one-bank', kind: 'suggests', title: 'Only bank 1 is lean',
            detail: `Bank 2 total trim at idle is ${pct(bi)}. A one-bank problem points to that side: intake gasket, injector or an exhaust leak before its oxygen sensor.`,
            next: 'Inspect bank 1 intake runners, injectors and exhaust manifold.' });
        }
      }
    }
  } else {
    if (has(0x23)) {
      const ri = idle.mean[0x23], rc = cruise.mean[0x23];
      if (rc < ri * 1.1) {
        findings.push({ id: 'rail-no-rise', kind: 'suggests', title: 'Rail pressure does not rise with rpm',
          detail: `Fuel rail pressure: ${ri.toFixed(0)} bar at idle, ${rc.toFixed(0)} bar at 2,500 rpm. It should climb clearly. This suggests fuel supply: clogged filter, air in the fuel, weak lift pump or high-pressure pump.`,
          next: 'Change or inspect the fuel filter; check for air in the lines; test lift pump pressure.' });
      }
      if (cruise.cv[0x23] > 0.08) {
        findings.push({ id: 'rail-unstable', kind: 'suggests', title: 'Rail pressure unsteady at 2,500 rpm',
          detail: `Rail pressure varies by about ±${(cruise.cv[0x23] * 100).toFixed(0)}% while rpm is steady. This suggests air in the fuel or a supply restriction.`,
          next: 'Check fuel filter and lines for air; test lift pump.' });
      }
    }
    if (idle.mean[0x2d] !== undefined || cruise.mean[0x2d] !== undefined) {
      const e = Math.max(Math.abs(idle.mean[0x2d] ?? 0), Math.abs(cruise.mean[0x2d] ?? 0));
      if (e > 10) {
        findings.push({ id: 'egr-error', kind: 'suggests', title: 'EGR not following its command',
          detail: `EGR error averages about ${e.toFixed(0)}% (it should stay near 0). This suggests a sticking or dirty EGR valve.`,
          next: 'Inspect and clean the EGR valve; check its wiring and actuator.' });
      }
    }
    if (has(0x34)) {
      const li = idle.mean[0x34], lc = cruise.mean[0x34];
      if (li >= 1.99 && lc >= 1.99) {
        findings.push({ id: 'lambda-limit', kind: 'info', title: 'Lambda reads at the limit of this sensor channel',
          detail: 'The value is pinned at about 2.0, so it cannot be judged from generic OBD here.', next: 'Read lambda with the MaxiSys live data.' });
      } else if (lc >= li) {
        findings.push({ id: 'lambda-no-drop', kind: 'suggests', title: 'Lambda does not drop under load',
          detail: `Lambda ${li.toFixed(2)} at idle, ${lc.toFixed(2)} at 2,500 rpm. A diesel normally gets richer (lower lambda) with load. This suggests too little fuel being delivered, or the sensor reading lean (exhaust leak before it, or an aging sensor).`,
          next: 'Check for exhaust leaks around the turbo and DPF; compare with a known-good sensor reading.' });
      }
    }
    if (!findings.some((f) => f.kind === 'suggests')) {
      findings.push({ id: 'diesel-normal', kind: 'normal', title: 'No lean pattern in this recording',
        detail: 'Rail pressure, EGR and lambda (as far as reported) look normal at idle and 2,500 rpm. The fault may be intermittent or appear under heavy load.',
        next: 'Check the freeze frame; record during a road test under load.' });
    }
  }
  if (enough && has(0x10) && cruise.mean[0x10] < idle.mean[0x10] * 1.5) {
    findings.push({ id: 'maf-flat', kind: 'suggests', title: 'Airflow barely rises with rpm',
      detail: `Airflow ${idle.mean[0x10].toFixed(1)} g/s at idle, ${cruise.mean[0x10].toFixed(1)} g/s at 2,500 rpm. It should roughly triple. This suggests the MAF reading low or an intake restriction.`,
      next: 'Inspect the air filter and intake; clean or test the MAF.' });
  }

  return {
    fuel: diesel ? 'diesel' : 'petrol', idle, cruise, enough, findings,
    codes: codes.filter((c) => LEAN_CODES[c]).map((c) => ({ code: c, hint: LEAN_CODES[c] })),
    missing,
  };
}
