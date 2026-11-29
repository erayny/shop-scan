import { useEffect, useRef, useState } from 'react';
import { AlertTriangle, CheckCircle2, Download, Info, RotateCcw } from 'lucide-react';
import { useConn } from '../conn';
import { Button, ButtonLink, Empty, StepList, type StepState } from '../kit';
import { getSettings, DEFAULT_SETTINGS, type Settings } from '../../db';
import { decodeDtcList, decodeMilStatus, displayValue, formatNumber, pidDef } from '../../obd/decode';
import { readLive, readSupportedPids } from '../../obd/scan';
import { analyzeLean, phaseOf, LEAN_PIDS_DIESEL, LEAN_PIDS_PETROL, IDLE_RPM, CRUISE_RPM, type LeanResult } from '../../obd/leancheck';
import { recordingCsv, recordingFileName, type RecordedRow } from '../../obd/recording';

const TARGET = 15; // readings wanted per phase

export function LeanCheck() {
  const conn = useConn();
  const [settings, setSettings] = useState<Settings>(DEFAULT_SETTINGS);
  const [prep, setPrep] = useState<{ diesel: boolean; codes: string[]; pids: number[] } | null>(null);
  const [error, setError] = useState('');
  const [rows, setRows] = useState<RecordedRow[]>([]);
  const [rpm, setRpm] = useState<number | null>(null);
  const [result, setResult] = useState<LeanResult | null>(null);
  const [run, setRun] = useState(0);
  const rowsRef = useRef<RecordedRow[]>([]);
  const doneRef = useRef(false);

  useEffect(() => { getSettings().then(setSettings); }, []);

  // Step 1-2: codes, fuel type, which sensors the car reports.
  useEffect(() => {
    if (!conn.elm) return;
    const elm = conn.elm;
    (async () => {
      try {
        const status = (await elm.request('0101')).map((m) => decodeMilStatus(m.data)).find(Boolean);
        const diesel = status?.diesel ?? false;
        const codes = new Set<string>();
        for (const mode of ['03', '07']) for (const m of await elm.request(mode)) decodeDtcList(m.data, elm.family).forEach((c) => codes.add(c));
        const sup = await readSupportedPids(elm);
        const pids = (diesel ? LEAN_PIDS_DIESEL : LEAN_PIDS_PETROL).filter((p) => sup.includes(p));
        if (!pids.includes(0x0c)) throw new Error('This car does not report engine RPM over OBD-II, so the lean check cannot tell idle from 2,500 rpm.');
        setPrep({ diesel, codes: [...codes], pids });
      } catch (e) { setError((e as Error).message); }
    })();
  }, [conn.elm, run]);

  // Step 3: sample until both phases have enough readings.
  useEffect(() => {
    if (!conn.elm || !prep) return;
    let alive = true;
    rowsRef.current = []; doneRef.current = false; setRows([]); setResult(null);
    (async () => {
      while (alive && !doneRef.current) {
        const values: Record<number, number> = {};
        for (const pid of prep.pids) {
          try { const v = await readLive(conn.elm!, pid); if (v !== null) values[pid] = v; } catch { /* skip */ }
        }
        if (!alive) return;
        if (values[0x0c] !== undefined) {
          setRpm(values[0x0c]);
          rowsRef.current.push({ t: Date.now(), values });
          setRows([...rowsRef.current]);
          const n = (ph: string) => rowsRef.current.filter((r) => phaseOf(r.values[0x0c]) === ph).length;
          if (n('idle') >= TARGET && n('cruise') >= TARGET) finish();
        }
        await new Promise((r) => setTimeout(r, 100));
      }
    })();
    return () => { alive = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [conn.elm, prep]);

  const finish = () => {
    doneRef.current = true;
    setResult(analyzeLean(rowsRef.current, prep!.diesel, prep!.codes));
  };
  const restart = () => { setPrep(null); setError(''); setRun((n) => n + 1); };

  if (!conn.elm) return <Empty title="Connect the adapter first"><ButtonLink to="/connect?next=/lean">Connect adapter</ButtonLink></Empty>;

  const nIdle = rows.filter((r) => phaseOf(r.values[0x0c]) === 'idle').length;
  const nCruise = rows.filter((r) => phaseOf(r.values[0x0c]) === 'cruise').length;
  const st = (n: number, active: boolean): StepState => (n >= TARGET ? 'done' : active ? 'running' : 'pending');
  const phase = phaseOf(rpm ?? undefined);

  return (
    <>
      <h1>Lean check</h1>
      <p className="muted">Engine warm, in park or neutral. The check compares readings at idle and at about 2,500 rpm and says which pattern they suggest. It is a guide for where to test next, not a diagnosis.</p>
      {error && <p className="err" role="alert">{error}</p>}
      {!prep && !error && <p className="muted">Reading codes and the sensors this car reports…</p>}
      {prep && !result && (
        <>
          <p className="small muted">{prep.diesel ? 'Diesel engine' : 'Petrol engine'} · recording {prep.pids.map((p) => pidDef(p)?.name).join(', ')}</p>
          <StepList steps={[
            { label: `Let it idle (${IDLE_RPM[0]}–${IDLE_RPM[1]} rpm)`, state: st(nIdle, nIdle < TARGET), detail: `${Math.min(nIdle, TARGET)} / ${TARGET} readings` },
            { label: `Hold about 2,500 rpm (${CRUISE_RPM[0]}–${CRUISE_RPM[1]})`, state: st(nCruise, nIdle >= TARGET), detail: `${Math.min(nCruise, TARGET)} / ${TARGET} readings` },
          ]} />
          <p role="status" style={{ fontSize: 'var(--fs-lg)' }}>
            {rpm === null ? 'Waiting for RPM…' : <>Now: <b>{Math.round(rpm)} rpm</b> {phase === 'other' ? <span className="muted">(between ranges, not counted)</span> : <span className="mon-ok">({phase === 'idle' ? 'idle' : '2,500 rpm'} reading)</span>}</>}
          </p>
          <div className="row"><Button variant="secondary" onClick={finish} disabled={rows.length === 0}>Finish now</Button></div>
        </>
      )}
      {result && prep && <LeanReport result={result} rows={rows} units={settings.units} onRestart={restart} vehicle={conn.adapterName} />}
    </>
  );
}

function LeanReport({ result, rows, units, onRestart, vehicle }: { result: LeanResult; rows: RecordedRow[]; units: Settings['units']; onRestart: () => void; vehicle: string }) {
  const icon = { suggests: <AlertTriangle size={22} aria-hidden />, normal: <CheckCircle2 size={22} aria-hidden />, info: <Info size={22} aria-hidden /> };
  const pids = [...new Set([...Object.keys(result.idle.mean), ...Object.keys(result.cruise.mean)].map(Number))].filter((p) => pidDef(p));
  const show = (p: number, v: number | undefined) => {
    if (v === undefined) return '—';
    const d = displayValue(pidDef(p)!, v, units);
    return `${formatNumber(d.value, d.unit)} ${d.unit}`;
  };
  const download = () => {
    const blob = new Blob([recordingCsv(rows, units, vehicle)], { type: 'text/csv' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob); a.download = recordingFileName(rows[0]?.t).replace('live', 'leancheck'); a.click();
    URL.revokeObjectURL(a.href);
  };
  return (
    <>
      <h2>What the data suggests</h2>
      {result.findings.map((f) => (
        <div key={f.id} className={`banner ${f.kind === 'suggests' ? 'banner-bad' : f.kind === 'normal' ? 'banner-ok' : ''}`} style={f.kind === 'info' ? { background: 'var(--c-surface)' } : undefined}>
          {icon[f.kind]}
          <div>
            <b>{f.title}</b>
            <span>{f.detail}</span>
            {f.next && <span style={{ display: 'block', marginTop: 6 }}><b style={{ display: 'inline', fontSize: 'inherit' }}>Next:</b> {f.next}</span>}
          </div>
        </div>
      ))}
      {result.codes.length > 0 && (
        <>
          <h2>Related codes on this car</h2>
          <div className="kv">{result.codes.map((c) => [<span key={c.code} className="mono">{c.code}</span>, <span key={c.code + 'h'} style={{ fontWeight: 400 }}>{c.hint}</span>])}</div>
        </>
      )}
      <h2>Idle vs 2,500 rpm</h2>
      <div className="kv" style={{ gridTemplateColumns: '1fr auto auto' }}>
        <span className="muted small">Sensor ({result.idle.n} / {result.cruise.n} readings)</span><span className="muted small">Idle</span><span className="muted small">2,500 rpm</span>
        {pids.flatMap((p) => [<span key={p}>{pidDef(p)!.name}</span>, <span key={p + 'i'}>{show(p, result.idle.mean[p])}</span>, <span key={p + 'c'}>{show(p, result.cruise.mean[p])}</span>])}
      </div>
      {result.missing.length > 0 && <p className="small muted" style={{ marginTop: 8 }}>Not reported by this car over generic OBD-II: {result.missing.map((p) => pidDef(p)?.name).join(', ')}. Use the MaxiSys live data for those.</p>}
      <div className="row" style={{ marginTop: 16 }}>
        <Button variant="secondary" onClick={download}><Download size={18} aria-hidden /> Save readings (CSV)</Button>
        <Button variant="ghost" onClick={onRestart}><RotateCcw size={18} aria-hidden /> Run again</Button>
      </div>
    </>
  );
}
