import { loadState, saveState, clearState } from './storage';

/**
 * Where the engine lives, resolved at runtime rather than baked into the bundle.
 *
 * The deployment this supports is: static frontend on a CDN, engine running in
 * Docker on a laptop, the two joined by a Cloudflare tunnel. A quick tunnel
 * (`cloudflared tunnel --url ...`) hands out a fresh random hostname every time
 * it restarts. With the address compiled in through VITE_ENGINE_URL that means
 * rebuilding and redeploying the frontend after every restart of the backend,
 * which makes the whole arrangement not worth having.
 *
 * Resolution order, first match wins:
 *
 *   1. ?engine=https://…  in the URL — persisted, so the link only has to be
 *      opened once. This is how a fresh tunnel URL gets adopted: paste the link
 *      into the phone, done.
 *   2. Whatever was stored by a previous visit or the settings dialog.
 *   3. VITE_ENGINE_URL from the build.
 *   4. localhost:5000, matching what docker-compose publishes.
 *
 * A named tunnel with a stable hostname makes 1 and 2 unnecessary. They exist
 * because a stable hostname needs a domain on Cloudflare, and this has to work
 * without one.
 */

const STORAGE_KEY = 'engineUrl';

const BUILD_DEFAULT: string =
  import.meta.env.VITE_ENGINE_URL ?? 'http://localhost:5000';


/** Strip a trailing slash so joining paths never produces a double slash. */
function normalise(url: string): string {
  return url.trim().replace(/\/+$/, '');
}

/**
 * Accept only absolute http(s) URLs.
 *
 * The value can arrive from a query parameter, which is attacker-controllable if
 * someone is handed a crafted link — so a `javascript:` scheme must never make it
 * as far as being stored, let alone used to build a fetch target.
 */
export function isValidEngineUrl(candidate: string): boolean {
  try {
    const parsed = new URL(normalise(candidate));
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch {
    return false;
  }
}

let cached: string | null = null;

/** The engine's base URL, with no trailing slash. */
export function engineUrl(): string {
  if (cached !== null) return cached;

  const fromQuery = new URLSearchParams(window.location.search).get('engine');
  if (fromQuery && isValidEngineUrl(fromQuery)) {
    const url = normalise(fromQuery);
    saveState(STORAGE_KEY, url);
    cached = url;
    // Drop the parameter from the address bar once it is stored: leaving it
    // there means every share of the link carries the tunnel address, and it
    // survives into browser history long after the tunnel is gone.
    const clean = new URL(window.location.href);
    clean.searchParams.delete('engine');
    window.history.replaceState({}, '', clean.toString());
    return url;
  }

  const stored = loadState<string | null>(STORAGE_KEY, null);
  if (stored && isValidEngineUrl(stored)) {
    cached = normalise(stored);
    return cached;
  }

  cached = normalise(BUILD_DEFAULT);
  return cached;
}

/** Point the client at a different engine. Returns false if the URL is unusable. */
export function setEngineUrl(url: string): boolean {
  if (!isValidEngineUrl(url)) return false;
  cached = normalise(url);
  saveState(STORAGE_KEY, cached);
  return true;
}

/** Forget the override and fall back to the build default. */
export function resetEngineUrl(): void {
  cached = null;
  clearState(STORAGE_KEY);
}

/**
 * Forget the engine entirely.
 *
 * Separate from resetEngineUrl because "point somewhere else" and "sign this
 * device out" are different intents: the first keeps the key, the second must
 * not.
 */
export function forgetEngine(): void {
  cached = null;
  clearState(STORAGE_KEY);
}

/** True when the address came from a query parameter or the settings dialog. */
export function isEngineUrlOverridden(): boolean {
  const stored = loadState<string | null>(STORAGE_KEY, null);
  return stored !== null && normalise(stored) !== normalise(BUILD_DEFAULT);
}

/** The address compiled into this build, shown in settings as the reset target. */
export function buildDefaultEngineUrl(): string {
  return normalise(BUILD_DEFAULT);
}

/**
 * The WebSocket origin for the current engine.
 *
 * https becomes wss, which is not optional: a page served over https cannot open
 * a plain ws:// socket, the browser blocks it as mixed content. Tunnelled engines
 * are always https, so this is the normal path rather than an edge case.
 */
export function engineSocketUrl(path: string): string {
  return `${engineUrl().replace(/^http/, 'ws')}${path}`;
}
