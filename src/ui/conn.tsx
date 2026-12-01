import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { Elm327 } from '../obd/elm327';
import { J2534Link } from '../obd/j2534';
import type { ObdLink } from '../obd/link';
import { BleTransport, type Transport } from '../obd/transport';
import { SimTransport } from '../obd/sim';

export type ConnStatus = 'disconnected' | 'connecting' | 'connected' | 'error';
export type InitStep = 'bluetooth' | 'reset' | 'protocol' | 'ecus';
export type ConnectKind = 'ble' | { bleDevice: BluetoothDevice } | { sim: string } | { j2534: string };

interface Conn {
  status: ConnStatus;
  elm: ObdLink | null;
  adapterName: string;
  protocol: string;
  error: string;
  step: InitStep | null;
  stepDetail: string;
  log: string[];
  isDemo: boolean;
  /** True while Liftside is re-opening a dropped Bluetooth link by itself. */
  reconnecting: boolean;
  connect: (kind: ConnectKind) => Promise<boolean>;
  disconnect: () => Promise<void>;
}

const Ctx = createContext<Conn | null>(null);

// Waits between automatic reconnect attempts after the Bluetooth link drops.
export const RECONNECT_DELAYS_MS = [500, 1500, 3000, 6000, 10000, 15000];
const KEEPALIVE_IDLE_MS = 25000;

type WakeLockSentinelLike = { release: () => Promise<void> };

export function ConnProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<ConnStatus>('disconnected');
  const [elm, setElm] = useState<ObdLink | null>(null);
  const [error, setError] = useState('');
  const [step, setStep] = useState<InitStep | null>(null);
  const [stepDetail, setStepDetail] = useState('');
  const [log, setLog] = useState<string[]>([]);
  const [isDemo, setIsDemo] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);
  const linkRef = useRef<ObdLink | Transport | null>(null);
  const reconnectRun = useRef(0);

  const onStep = (s: 'reset' | 'protocol' | 'ecus', d?: string) => { setStep(s); setStepDetail(d ?? ''); };
  const addLog = (l: string) => setLog((prev) => [...prev.slice(-200), l]);

  /** The link dropped without the user asking: try to bring the same adapter back. */
  const autoReconnect = useCallback(async (t: Transport, e: Elm327) => {
    const run = ++reconnectRun.current;
    setReconnecting(true); setStatus('connecting'); setStep('reset'); setError('');
    addLog('— connection lost, reconnecting —');
    for (const wait of RECONNECT_DELAYS_MS) {
      await new Promise((r) => setTimeout(r, wait));
      if (reconnectRun.current !== run || linkRef.current !== t) return; // user disconnected or connected elsewhere
      try {
        await t.reconnect!();
        await e.init(onStep);
        if (reconnectRun.current !== run) return;
        addLog('— reconnected —');
        setReconnecting(false); setStatus('connected');
        return;
      } catch (err) {
        addLog(`reconnect failed: ${(err as Error).message}`);
      }
    }
    if (reconnectRun.current !== run) return;
    setReconnecting(false); setElm(null); setStep(null); setStatus('error');
    setError('The adapter connection was lost and could not be restored. Check the adapter is plugged in and the ignition is on, then connect again.');
  }, []);

  const connect = useCallback(async (kind: ConnectKind) => {
    reconnectRun.current++;
    setReconnecting(false);
    setError(''); setLog([]); setStatus('connecting'); setStepDetail('');

    if (typeof kind === 'object' && 'j2534' in kind) {
      setStep('reset');
      const link = new J2534Link();
      linkRef.current = link;
      try {
        await link.init(kind.j2534, onStep);
        setElm(link); setIsDemo(link.adapterName.startsWith('Demo')); setStatus('connected');
        return true;
      } catch (err) {
        setError((err as Error).message); setStatus('error');
        return false;
      }
    }

    setStep('bluetooth');
    const isSim = typeof kind === 'object' && 'sim' in kind;
    const t: Transport = kind === 'ble' ? new BleTransport()
      : 'bleDevice' in (kind as object) ? new BleTransport((kind as { bleDevice: BluetoothDevice }).bleDevice)
      : new SimTransport((kind as { sim: string }).sim, 25);
    linkRef.current = t;
    if (t instanceof BleTransport) t.log = addLog;
    try {
      await t.connect();
      const e = new Elm327(t, { log: addLog });
      t.onDisconnect(() => {
        if (linkRef.current !== t) return; // the user disconnected
        if (t.reconnect) autoReconnect(t, e);
        else { setStatus('disconnected'); setElm(null); setStep(null); }
      });
      await e.init(onStep);
      setElm(e); setIsDemo(isSim); setStatus('connected');
      // Test hook for the demo adapter only: lets the browser tests drop the link.
      if (isSim) (window as unknown as { __liftsideSim?: SimTransport }).__liftsideSim = t as SimTransport;
      return true;
    } catch (err) {
      // User closed the browser's device chooser: not an error worth shouting about.
      if ((err as Error).name === 'NotFoundError') { setStatus('disconnected'); setStep(null); return false; }
      setError((err as Error).message); setStatus('error');
      t.disconnect().catch(() => {});
      return false;
    }
  }, [autoReconnect]);

  const disconnect = useCallback(async () => {
    reconnectRun.current++;
    const l = linkRef.current;
    linkRef.current = null;
    setReconnecting(false); setElm(null); setStatus('disconnected'); setStep(null);
    if (l && 'close' in l) await l.close().catch(() => {});
    else if (l) await l.disconnect().catch(() => {});
  }, []);

  // Keep-alive: some adapters go to sleep when nothing is asked for a while.
  useEffect(() => {
    if (status !== 'connected' || !(elm instanceof Elm327)) return;
    const timer = setInterval(() => {
      if (Date.now() - elm.lastActivity > KEEPALIVE_IDLE_MS) elm.voltage().catch(() => {});
    }, 5000);
    return () => clearInterval(timer);
  }, [status, elm]);

  // Keep the screen on while connected: a sleeping tablet drops the Bluetooth link.
  useEffect(() => {
    if (status !== 'connected' && !reconnecting) return;
    const nav = navigator as Navigator & { wakeLock?: { request: (t: 'screen') => Promise<WakeLockSentinelLike> } };
    if (!nav.wakeLock) return;
    let lock: WakeLockSentinelLike | null = null;
    let alive = true;
    const take = () => {
      if (document.visibilityState !== 'visible') return;
      nav.wakeLock!.request('screen').then((l) => { if (alive) lock = l; else l.release(); }).catch(() => {});
    };
    take();
    document.addEventListener('visibilitychange', take);
    return () => { alive = false; document.removeEventListener('visibilitychange', take); lock?.release().catch(() => {}); };
  }, [status, reconnecting]);

  return (
    <Ctx.Provider value={{
      status, elm, adapterName: elm?.adapterName ?? '', protocol: elm?.protocolName ?? '',
      error, step, stepDetail, log, isDemo, reconnecting, connect, disconnect,
    }}>
      {children}
    </Ctx.Provider>
  );
}

export function useConn(): Conn {
  const c = useContext(Ctx);
  if (!c) throw new Error('useConn outside ConnProvider');
  return c;
}
