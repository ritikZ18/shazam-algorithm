import { useCallback, useEffect, useRef, useState } from 'react';
import { loadState, saveState } from '../lib/storage';

/**
 * useState that survives a reload.
 *
 * The initial value is read lazily so the localStorage hit happens once per
 * mount rather than on every render, and writes are debounced because history
 * updates arrive in bursts — a resolved recognition writes the entry, then the
 * download job state three or four times in quick succession, and each
 * JSON.stringify of the full list on the main thread is wasted work.
 *
 * Cross-tab sync is handled too: two tabs open on the same engine should not
 * disagree about what is in history.
 */

const WRITE_DEBOUNCE_MS = 250;

export function usePersistentState<T>(
  key: string,
  initial: T,
): [T, (update: T | ((prev: T) => T)) => void] {
  const [value, setValue] = useState<T>(() => loadState(key, initial));
  const timerRef = useRef<number | undefined>(undefined);
  const latestRef = useRef(value);

  useEffect(() => {
    latestRef.current = value;

    window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => {
      saveState(key, latestRef.current);
    }, WRITE_DEBOUNCE_MS);

    return () => window.clearTimeout(timerRef.current);
  }, [key, value]);

  // A pending debounced write would be lost if the page went away first. This is
  // the reliable moment to flush on mobile: iOS Safari frequently never fires
  // beforeunload, but it does fire visibilitychange when the app is backgrounded.
  useEffect(() => {
    const flush = () => {
      if (document.visibilityState === 'hidden') {
        window.clearTimeout(timerRef.current);
        saveState(key, latestRef.current);
      }
    };
    document.addEventListener('visibilitychange', flush);
    window.addEventListener('pagehide', flush);
    return () => {
      document.removeEventListener('visibilitychange', flush);
      window.removeEventListener('pagehide', flush);
    };
  }, [key]);

  // Another tab wrote this key. The storage event does not fire in the tab that
  // performed the write, so there is no feedback loop here.
  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.key !== `shazam:${key}`) return;
      setValue(loadState(key, initial));
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
    // `initial` is only a fallback for a failed read; re-subscribing when a
    // caller passes a fresh object literal would thrash the listener.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  const update = useCallback((next: T | ((prev: T) => T)) => {
    setValue((prev) =>
      typeof next === 'function' ? (next as (p: T) => T)(prev) : next,
    );
  }, []);

  return [value, update];
}
