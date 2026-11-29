// Instrument-style visuals: analog gauges, a multi-trace scope graph, and a
// system health ring. All colours come from theme tokens, so they work light and dark.
import { useEffect, useRef, useState } from 'react';

// ---------- Gauge ----------

export interface Zone { from: number; to: number; kind: 'warn' | 'danger' }

const START = -120; // degrees, 0 = straight up
const SWEEP = 240;

export function gaugeAngle(v: number, min: number, max: number): number {
  const f = Math.min(1, Math.max(0, (v - min) / (max - min || 1)));
  return START + f * SWEEP;
}

function polar(cx: number, cy: number, r: number, deg: number) {
  const a = ((deg - 90) * Math.PI) / 180;
  return { x: cx + r * Math.cos(a), y: cy + r * Math.sin(a) };
}

function arc(cx: number, cy: number, r: number, a0: number, a1: number) {
  const p0 = polar(cx, cy, r, a0);
  const p1 = polar(cx, cy, r, a1);
  return `M ${p0.x.toFixed(2)} ${p0.y.toFixed(2)} A ${r} ${r} 0 ${a1 - a0 > 180 ? 1 : 0} 1 ${p1.x.toFixed(2)} ${p1.y.toFixed(2)}`;
}

/** Nice round tick values between min and max. */
export function ticks(min: number, max: number, target = 8): number[] {
  const span = max - min;
  const raw = span / target;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => span / s <= target) ?? 10 * mag;
  const out: number[] = [];
  for (let v = Math.ceil(min / step) * step; v <= max + 1e-9; v += step) out.push(+v.toFixed(6));
  return out;
}

const short = (v: number) => (Math.abs(v) >= 1000 ? `${+(v / 1000).toFixed(1)}k` : `${+v.toFixed(1)}`);

export function Gauge({ label, value, min, max, unit, zones = [], digits = 0, stale }: {
  label: string; value: number | null; min: number; max: number; unit: string; zones?: Zone[]; digits?: number; stale?: boolean;
}) {
  const cx = 100, cy = 100, r = 78;
  const angle = value === null ? START : gaugeAngle(value, min, max);
  const zoneHit = value !== null && zones.find((z) => value >= z.from && value <= z.to);
  return (
    <figure className={`gauge ${stale ? 'stale' : ''} ${zoneHit ? `gauge-${zoneHit.kind}` : ''}`} aria-label={`${label}: ${value === null ? 'no reading' : `${value.toFixed(digits)} ${unit}`}`}>
      <svg viewBox="0 0 200 168" role="img" aria-hidden="true">
        <path d={arc(cx, cy, r, START, START + SWEEP)} className="g-track" />
        {zones.map((z, i) => (
          <path key={i} d={arc(cx, cy, r, gaugeAngle(z.from, min, max), gaugeAngle(z.to, min, max))} className={`g-zone g-zone-${z.kind}`} />
        ))}
        {value !== null && <path d={arc(cx, cy, r, START, Math.max(START + 0.5, angle))} className="g-fill" />}
        {ticks(min, max).map((t) => {
          const a = gaugeAngle(t, min, max);
          const p0 = polar(cx, cy, r - 12, a), p1 = polar(cx, cy, r - 4, a), pl = polar(cx, cy, r - 24, a);
          return (
            <g key={t}>
              <line x1={p0.x} y1={p0.y} x2={p1.x} y2={p1.y} className="g-tick" />
              <text x={pl.x} y={pl.y} className="g-tick-label" textAnchor="middle" dominantBaseline="middle">{short(t)}</text>
            </g>
          );
        })}
        <g className="g-needle" style={{ transform: `rotate(${angle}deg)` }}>
          <line x1={cx} y1={cy + 10} x2={cx} y2={cy - r + 14} />
        </g>
        <circle cx={cx} cy={cy} r="6" className="g-hub" />
        <text x={cx} y={cy + 38} className="g-value" textAnchor="middle">{value === null ? '—' : value.toFixed(digits)}</text>
        <text x={cx} y={cy + 56} className="g-unit" textAnchor="middle">{unit}</text>
      </svg>
      <figcaption>{label}</figcaption>
    </figure>
  );
}

// ---------- Multi-trace graph ----------

export interface Trace { label: string; unit: string; colorVar: string; points: { t: number; v: number }[]; min?: number; max?: number; digits?: number }

export function ScopeGraph({ traces, windowSec = 60, height = 320 }: { traces: Trace[]; windowSec?: number; height?: number }) {
  const wrap = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const [width, setWidth] = useState(800);
  const [hoverX, setHoverX] = useState<number | null>(null);

  useEffect(() => {
    const el = wrap.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setWidth(Math.max(280, Math.floor(e.contentRect.width))));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const now = Math.max(Date.now(), ...traces.flatMap((t) => t.points.map((p) => p.t)));
  const t0 = now - windowSec * 1000;
  const pad = { l: 8, r: 8, t: 10, b: 22 };
  const plotW = width - pad.l - pad.r;
  const plotH = height - pad.t - pad.b;
  const xOf = (t: number) => pad.l + ((t - t0) / (windowSec * 1000)) * plotW;
  const range = (tr: Trace) => {
    const vis = tr.points.filter((p) => p.t >= t0).map((p) => p.v);
    let lo = tr.min ?? Math.min(...vis), hi = tr.max ?? Math.max(...vis);
    if (!isFinite(lo) || !isFinite(hi)) { lo = 0; hi = 1; }
    if (hi - lo < 1e-6) { lo -= 1; hi += 1; }
    return [lo, hi] as const;
  };

  useEffect(() => {
    const c = canvas.current;
    if (!c) return;
    const dpr = window.devicePixelRatio || 1;
    c.width = width * dpr; c.height = height * dpr;
    const g = c.getContext('2d')!;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, width, height);
    const css = getComputedStyle(c);
    const col = (v: string) => css.getPropertyValue(v).trim() || '#888';
    // grid: 10 s verticals, quarters horizontally
    g.strokeStyle = col('--c-grid'); g.lineWidth = 1;
    g.font = '11px ' + (css.getPropertyValue('--font-sans') || 'sans-serif');
    g.fillStyle = col('--c-text-muted');
    for (let s = 0; s <= windowSec; s += 10) {
      const x = xOf(t0 + s * 1000);
      g.beginPath(); g.moveTo(x, pad.t); g.lineTo(x, pad.t + plotH); g.stroke();
      if (s < windowSec) g.fillText(`-${windowSec - s}s`, x + 3, height - 6);
    }
    for (let i = 0; i <= 4; i++) {
      const y = pad.t + (plotH * i) / 4;
      g.beginPath(); g.moveTo(pad.l, y); g.lineTo(pad.l + plotW, y); g.stroke();
    }
    // traces, each on its own scale
    for (const tr of traces) {
      const [lo, hi] = range(tr);
      const pts = tr.points.filter((p) => p.t >= t0 - 2000);
      if (pts.length < 2) continue;
      g.strokeStyle = col(tr.colorVar); g.lineWidth = 2; g.lineJoin = 'round';
      g.beginPath();
      pts.forEach((p, i) => {
        const x = xOf(p.t), y = pad.t + plotH - ((p.v - lo) / (hi - lo)) * plotH;
        if (i === 0) g.moveTo(x, y); else g.lineTo(x, y);
      });
      g.stroke();
      const last = pts[pts.length - 1];
      g.fillStyle = col(tr.colorVar);
      g.beginPath(); g.arc(xOf(last.t), pad.t + plotH - ((last.v - lo) / (hi - lo)) * plotH, 3.5, 0, Math.PI * 2); g.fill();
    }
    if (hoverX !== null) {
      g.strokeStyle = col('--c-text-muted'); g.setLineDash([4, 4]);
      g.beginPath(); g.moveTo(hoverX, pad.t); g.lineTo(hoverX, pad.t + plotH); g.stroke(); g.setLineDash([]);
    }
  });

  const hoverT = hoverX === null ? null : t0 + ((hoverX - pad.l) / plotW) * windowSec * 1000;
  const at = (tr: Trace) => {
    if (hoverT === null) return tr.points[tr.points.length - 1];
    let best = tr.points[0];
    for (const p of tr.points) if (Math.abs(p.t - hoverT) < Math.abs((best?.t ?? 0) - hoverT)) best = p;
    return best;
  };

  return (
    <div className="scope">
      <div className="scope-legend">
        {traces.map((tr) => {
          const p = at(tr);
          const [lo, hi] = range(tr);
          return (
            <div key={tr.label} className="scope-key">
              <span className="swatch" style={{ background: `var(${tr.colorVar})` }} aria-hidden />
              <span className="scope-name">{tr.label}</span>
              <b className="scope-val">{p ? p.v.toFixed(tr.digits ?? 1) : '—'} <small>{tr.unit}</small></b>
              <span className="scope-range">{short(lo)}–{short(hi)}</span>
            </div>
          );
        })}
        {hoverT !== null && <span className="scope-at">{((now - hoverT) / 1000).toFixed(1)} s ago</span>}
      </div>
      <div ref={wrap} className="scope-plot" onPointerMove={(e) => setHoverX(e.nativeEvent.offsetX)} onPointerLeave={() => setHoverX(null)}>
        <canvas ref={canvas} style={{ width: '100%', height }} role="img" aria-label={`Graph of ${traces.map((t) => t.label).join(', ')} over the last ${windowSec} seconds`} />
      </div>
    </div>
  );
}

// ---------- Health ring ----------

export function HealthRing({ ok, fault, size = 132 }: { ok: number; fault: number; size?: number }) {
  const total = Math.max(1, ok + fault);
  const r = 52, c = 2 * Math.PI * r;
  const faultLen = (fault / total) * c;
  return (
    <svg className="ring" width={size} height={size} viewBox="0 0 132 132" role="img" aria-label={`${ok} systems OK, ${fault} with faults`}>
      <circle cx="66" cy="66" r={r} className="ring-ok" />
      {fault > 0 && <circle cx="66" cy="66" r={r} className="ring-fault" strokeDasharray={`${faultLen} ${c - faultLen}`} transform="rotate(-90 66 66)" />}
      <text x="66" y="62" textAnchor="middle" className="ring-num">{fault > 0 ? fault : ok}</text>
      <text x="66" y="82" textAnchor="middle" className="ring-cap">{fault > 0 ? (fault === 1 ? 'system fault' : 'system faults') : 'systems OK'}</text>
    </svg>
  );
}
