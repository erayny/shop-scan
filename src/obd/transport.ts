// A byte pipe to an ELM327-compatible adapter. Text in, text out.
export interface Transport {
  readonly name: string;
  connect(): Promise<void>;
  disconnect(): Promise<void>;
  write(text: string): Promise<void>;
  onData(cb: (chunk: string) => void): void;
  onDisconnect(cb: () => void): void;
  /** Re-open the link to the same adapter after it dropped (no device picker). Optional. */
  reconnect?(): Promise<void>;
}

// GATT layouts used by common BLE OBD adapters. We try each in turn.
const KNOWN_SERVICES: string[] = [
  '0000fff0-0000-1000-8000-00805f9b34fb', // many ELM327 BLE clones (notify FFF1, write FFF2)
  '0000ffe0-0000-1000-8000-00805f9b34fb', // HM-10 style (FFE1 notify+write)
  '000018f0-0000-1000-8000-00805f9b34fb', // OBDLink CX / Vgate (2AF0 notify, 2AF1 write)
  'e7810a71-73ae-499d-8c15-faa9aef0c3f2', // Vgate iCar Pro BLE
];

// Known notify/write channel pairs for the common adapter families, tried before guessing.
const u16 = (n: string) => `0000${n}-0000-1000-8000-00805f9b34fb`;
const VGATE_CHAR = 'bef8d6c9-9c21-4c9e-b632-bd58c1009f9f';
const KNOWN_PAIRS: { service: string; rx: string; tx: string }[] = [
  { service: u16('fff0'), rx: u16('fff1'), tx: u16('fff2') },
  { service: u16('ffe0'), rx: u16('ffe1'), tx: u16('ffe1') },
  { service: u16('18f0'), rx: u16('2af0'), tx: u16('2af1') },
  { service: KNOWN_SERVICES[3], rx: VGATE_CHAR, tx: VGATE_CHAR },
];

const REMEMBER_KEY = 'liftside-ble-adapter';
const short = (uuid: string) => (uuid.startsWith('0000') && uuid.endsWith('-0000-1000-8000-00805f9b34fb') ? uuid.slice(4, 8).toUpperCase() : uuid.slice(0, 8));

export function bluetoothAvailable(): boolean {
  return typeof navigator !== 'undefined' && 'bluetooth' in navigator;
}

type BluetoothWithDevices = Bluetooth & { getDevices?: () => Promise<BluetoothDevice[]> };

/** The adapter used last time, if Chrome still allows us to reach it without the picker. */
export async function rememberedAdapter(): Promise<BluetoothDevice | null> {
  if (!bluetoothAvailable()) return null;
  const bt = navigator.bluetooth as BluetoothWithDevices;
  if (!bt.getDevices) return null;
  let id: string | null = null;
  try { id = JSON.parse(localStorage.getItem(REMEMBER_KEY) || 'null')?.id ?? null; } catch { /* ignore */ }
  if (!id) return null;
  try {
    return (await bt.getDevices()).find((d) => d.id === id) ?? null;
  } catch {
    return null;
  }
}

export class BleTransport implements Transport {
  name = 'Bluetooth adapter';
  private device?: BluetoothDevice;
  private rx?: BluetoothRemoteGATTCharacteristic;
  private tx?: BluetoothRemoteGATTCharacteristic;
  private dataCbs: ((c: string) => void)[] = [];
  private discCbs: (() => void)[] = [];
  private decoder = new TextDecoder();
  private encoder = new TextEncoder();
  private closing = false;
  private writeWithoutResponse = true;
  /** Step-by-step notes on finding the adapter's channels, shown in the Adapter log. */
  log: (line: string) => void = () => {};
  private onValue = (e: Event) => {
    const v = (e.target as BluetoothRemoteGATTCharacteristic).value!;
    const chunk = this.decoder.decode(v);
    this.dataCbs.forEach((cb) => cb(chunk));
  };
  private onGattLost = () => { if (!this.closing) this.discCbs.forEach((cb) => cb()); };

  /** Pass a remembered device to reconnect without showing the picker. */
  constructor(device?: BluetoothDevice) {
    if (device) this.useDevice(device);
  }

  private useDevice(d: BluetoothDevice) {
    this.device = d;
    this.name = d.name || 'Bluetooth adapter';
    d.removeEventListener('gattserverdisconnected', this.onGattLost);
    d.addEventListener('gattserverdisconnected', this.onGattLost);
  }

  async connect(): Promise<void> {
    if (!bluetoothAvailable()) throw new Error('This browser cannot use Bluetooth. Open the app in Chrome on Android.');
    if (!this.device) {
      this.useDevice(await navigator.bluetooth.requestDevice({ acceptAllDevices: true, optionalServices: KNOWN_SERVICES }));
    }
    await this.openGatt();
    try { localStorage.setItem(REMEMBER_KEY, JSON.stringify({ id: this.device!.id, name: this.name })); } catch { /* ignore */ }
  }

  async reconnect(): Promise<void> {
    if (!this.device) throw new Error('No adapter to reconnect to.');
    await this.openGatt();
  }

  private async openGatt() {
    this.closing = false;
    const server = this.device!.gatt!.connected ? this.device!.gatt! : await this.device!.gatt!.connect();
    // Drop listeners from an earlier connection so every chunk is delivered once.
    this.rx?.removeEventListener('characteristicvaluechanged', this.onValue);
    this.rx = this.tx = undefined;
    let lastErr = '';
    for (const uuid of KNOWN_SERVICES) {
      let service: BluetoothRemoteGATTService;
      try { service = await server.getPrimaryService(uuid); } catch { continue; }
      const chars = await service.getCharacteristics();
      this.log(`service ${short(uuid)}: ${chars.map((c) => `${short(c.uuid)}[${['read', 'write', 'writeWithoutResponse', 'notify', 'indicate'].filter((p) => c.properties[p as keyof BluetoothCharacteristicProperties]).join(',')}]`).join(' ')}`);
      // Known pair first, then every notify/indicate channel with every writable channel.
      const known = KNOWN_PAIRS.find((k) => k.service === uuid);
      const rxs = chars.filter((c) => c.properties.notify || c.properties.indicate);
      const txs = chars.filter((c) => c.properties.write || c.properties.writeWithoutResponse);
      const order = <T extends BluetoothRemoteGATTCharacteristic>(list: T[], first?: string) =>
        [...list].sort((a, b) => Number(b.uuid === first) - Number(a.uuid === first));
      for (const rx of order(rxs, known?.rx)) {
        try {
          rx.removeEventListener('characteristicvaluechanged', this.onValue);
          rx.addEventListener('characteristicvaluechanged', this.onValue);
          await rx.startNotifications();
        } catch (e) {
          rx.removeEventListener('characteristicvaluechanged', this.onValue);
          lastErr = `listening on ${short(rx.uuid)}: ${(e as Error).message}`;
          this.log(lastErr);
          continue;
        }
        for (const tx of order(txs, known?.tx)) {
          for (const noResponse of [tx.properties.writeWithoutResponse, !tx.properties.writeWithoutResponse]) {
            if (noResponse ? !tx.properties.writeWithoutResponse && !tx.properties.write : !tx.properties.write && !tx.properties.writeWithoutResponse) continue;
            try {
              const probe = new TextEncoder().encode('\r');
              if (noResponse) await tx.writeValueWithoutResponse(probe); else await tx.writeValueWithResponse(probe);
              this.rx = rx; this.tx = tx; this.writeWithoutResponse = noResponse;
              this.log(`using ${short(rx.uuid)} to listen, ${short(tx.uuid)} to write (${noResponse ? 'without' : 'with'} response)`);
              return;
            } catch (e) {
              lastErr = `writing to ${short(tx.uuid)} ${noResponse ? 'without' : 'with'} response: ${(e as Error).message}`;
              this.log(lastErr);
            }
          }
        }
        try { await rx.stopNotifications(); } catch { /* ignore */ }
        rx.removeEventListener('characteristicvaluechanged', this.onValue);
      }
    }
    this.closing = true;
    server.disconnect();
    throw new Error(lastErr
      ? `The adapter connected but refused Liftside (${lastErr}). Send a screenshot of the Adapter log below.`
      : 'That device is not a supported OBD adapter. Use a Bluetooth LE (BLE) ELM327-compatible adapter. Classic-only Bluetooth adapters cannot be used from Chrome.');
  }

  async disconnect(): Promise<void> {
    this.closing = true;
    this.device?.gatt?.disconnect();
  }

  async write(text: string): Promise<void> {
    if (!this.tx) throw new Error('The adapter is not connected.');
    const bytes = this.encoder.encode(text);
    for (let i = 0; i < bytes.length; i += 20) {
      const part = bytes.slice(i, i + 20);
      if (this.writeWithoutResponse) await this.tx.writeValueWithoutResponse(part);
      else await this.tx.writeValueWithResponse(part);
    }
  }

  onData(cb: (c: string) => void) { this.dataCbs.push(cb); }
  onDisconnect(cb: () => void) { this.discCbs.push(cb); }
}
