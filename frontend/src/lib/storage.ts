/**
 * Versioned localStorage.
 *
 * State lives in the browser rather than in memory so a reload, a backgrounded
 * tab reaped by iOS, or a crash mid-download does not lose the user's history.
 * That is the whole point of this module, and it is why every read has to cope
 * with data written by an older build.
 *
 * Three failure modes are handled explicitly because all three happen in the
 * field: storage disabled entirely (Safari private browsing throws on write),
 * the quota exceeded, and a payload written by a schema this build no longer
 * understands. In every case the app keeps running with the in-memory fallback;
 * losing history is never worth a white screen.
 */

const NAMESPACE = 'shazam';
const SCHEMA_VERSION = 1;

interface Envelope<T> {
  v: number;
  data: T;
}

/** Used when localStorage is unavailable, so callers need no special path. */
const memoryFallback = new Map<string, string>();

let storageAvailable: boolean | null = null;

function available(): boolean {
  if (storageAvailable !== null) return storageAvailable;
  try {
    const probe = `${NAMESPACE}:probe`;
    window.localStorage.setItem(probe, '1');
    window.localStorage.removeItem(probe);
    storageAvailable = true;
  } catch {
    // Private browsing, disabled cookies, or an embedded webview.
    storageAvailable = false;
  }
  return storageAvailable;
}

function fullKey(key: string): string {
  return `${NAMESPACE}:${key}`;
}

export function loadState<T>(key: string, fallback: T): T {
  const k = fullKey(key);
  try {
    const raw = available()
      ? window.localStorage.getItem(k)
      : (memoryFallback.get(k) ?? null);
    if (raw === null) return fallback;

    const parsed = JSON.parse(raw) as Envelope<T>;
    // A payload from a different schema is discarded rather than migrated.
    // Migration is worth writing once the shape stabilises; before then a
    // half-correct migration is harder to debug than a reset.
    if (parsed.v !== SCHEMA_VERSION) return fallback;
    return parsed.data;
  } catch {
    return fallback;
  }
}

export function saveState<T>(key: string, data: T): void {
  const k = fullKey(key);
  const payload = JSON.stringify({ v: SCHEMA_VERSION, data } satisfies Envelope<T>);
  try {
    if (available()) {
      window.localStorage.setItem(k, payload);
    } else {
      memoryFallback.set(k, payload);
    }
  } catch {
    // Almost always QuotaExceededError. History is the only thing that grows,
    // and useHistory caps its own length, so the honest response is to drop the
    // write rather than start evicting keys this module does not own.
    memoryFallback.set(k, payload);
  }
}

export function clearState(key: string): void {
  const k = fullKey(key);
  memoryFallback.delete(k);
  try {
    if (available()) window.localStorage.removeItem(k);
  } catch {
    /* nothing useful to do */
  }
}

/** True when writes will survive a reload. Surfaced in the UI so the user is not
 *  quietly promised persistence that is not happening. */
export function isPersistent(): boolean {
  return available();
}

export const StorageKeys = {
  history: 'history',
  preferences: 'preferences',
} as const;
