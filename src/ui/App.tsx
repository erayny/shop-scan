import { useEffect, useState } from 'react';
import { HashRouter, Link, NavLink, Route, Routes, useLocation, useNavigate } from 'react-router';
import { Activity, ChevronLeft, FileText, Gauge as GaugeIcon, House, Settings as Cog, Stethoscope, Wind } from 'lucide-react';
import { ConnProvider, useConn } from './conn';
import { StatusPill, ToastProvider } from './kit';
import { Home, Connect, SettingsScreen } from './screens/basic';
import { NewScan, RunScan, ScanView, Report } from './screens/scan';
import { Reports, VehicleHistory, Live, DesignGallery } from './screens/more';
import { LeanCheck } from './screens/lean';
import { BRAND } from '../brand';
import { applyTheme, getSettings, isDesktopApp } from '../db';
import { ecuName } from '../obd/decode';

function SidePanel() {
  const conn = useConn();
  const [volts, setVolts] = useState<number | null>(null);
  useEffect(() => {
    if (!conn.elm) { setVolts(null); return; }
    let alive = true;
    const read = () => conn.elm?.voltage().then((v) => alive && setVolts(v)).catch(() => {});
    read();
    const t = setInterval(read, 20000);
    return () => { alive = false; clearInterval(t); };
  }, [conn.elm]);
  const nav = [
    { to: '/', label: 'Home', icon: House, end: true },
    { to: '/scan/new', label: 'Diagnose', icon: Stethoscope },
    { to: '/live', label: 'Live data', icon: GaugeIcon },
    { to: '/lean', label: 'Lean check', icon: Wind },
    { to: '/reports', label: 'Reports', icon: FileText },
    { to: '/settings', label: 'Settings', icon: Cog },
  ];
  return (
    <aside className="side" aria-label="Navigation and connection">
      <nav>
        {nav.map(({ to, label, icon: Icon, end }) => (
          <NavLink key={to} to={to} end={end} className={({ isActive }) => (isActive ? 'active' : undefined)}>
            <Icon size={20} aria-hidden /> {label}
          </NavLink>
        ))}
      </nav>
      <div className="side-card" aria-live="polite">
        <h4>Connection</h4>
        <Link to="/connect"><StatusPill status={conn.status} label={conn.reconnecting ? 'Reconnecting…' : undefined} /></Link>
        {conn.status === 'connected' ? (
          <>
            <span><b>{conn.adapterName}</b></span>
            <span className="muted">{conn.protocol}</span>
            <div className="mods">{conn.elm?.ecus.map((e) => <span key={e} title={ecuName(e)}>{e}</span>)}</div>
          </>
        ) : <span className="muted">No vehicle connected.</span>}
      </div>
      {conn.status === 'connected' && (
        <div className="side-card">
          <h4><Activity size={12} aria-hidden /> Battery</h4>
          <span className="big">{volts === null ? '—' : `${volts.toFixed(1)} V`}</span>
          <span className="muted">{volts === null ? 'Not reported' : volts >= 13.2 ? 'Charging' : volts >= 12.4 ? 'Engine off, healthy' : 'Low: charge or test the battery'}</span>
        </div>
      )}
      <span className="foot">{BRAND.name} · {isDesktopApp() ? 'desktop' : 'web'} · reads and clears codes only</span>
    </aside>
  );
}

function Shell() {
  const conn = useConn();
  const loc = useLocation();
  const nav = useNavigate();
  const home = loc.pathname === '/';
  useEffect(() => { getSettings().then(applyTheme); }, []);
  return (
    <>
      <header className="topbar">
        {!home && <button className="back btn-ghost" style={{ color: 'inherit', border: 0 }} onClick={() => nav(-1)} aria-label="Back"><ChevronLeft size={24} /></button>}
        <Link to="/" className="brand"><Stethoscope size={22} aria-hidden /> {BRAND.name}</Link>
        <span className="spacer" />
        <Link to="/connect" aria-label="Adapter connection"><StatusPill status={conn.status} label={conn.reconnecting ? 'Reconnecting…' : undefined} /></Link>
      </header>
      {conn.isDemo && conn.status === 'connected' && <div className="demo-banner">Demo car connected: results are simulated.</div>}
      <div className="shell">
        <SidePanel />
        <main>
          <Routes>
            <Route path="/" element={<Home />} />
            <Route path="/connect" element={<Connect />} />
            <Route path="/scan/new" element={<NewScan />} />
            <Route path="/scan/:id/run" element={<RunScan />} />
            <Route path="/scan/:id/report" element={<Report />} />
            <Route path="/scan/:id" element={<ScanView />} />
            <Route path="/reports" element={<Reports />} />
            <Route path="/vehicles/:key" element={<VehicleHistory />} />
            <Route path="/live" element={<Live />} />
            <Route path="/lean" element={<LeanCheck />} />
            <Route path="/settings" element={<SettingsScreen />} />
            <Route path="/design" element={<DesignGallery />} />
            <Route path="*" element={<p>Page not found. <Link to="/">Home</Link></p>} />
          </Routes>
        </main>
      </div>
    </>
  );
}

export default function App() {
  return (
    <HashRouter>
      <ConnProvider>
        <ToastProvider>
          <Shell />
        </ToastProvider>
      </ConnProvider>
    </HashRouter>
  );
}
