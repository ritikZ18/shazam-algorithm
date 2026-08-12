import { useCallback, useEffect, useState } from 'react';
import { ApiError, fetchStats } from '../lib/api';
import type { EngineStats } from '../lib/types';

const POLL_INTERVAL_MS = 30_000;

export interface UseEngineStats {
  stats: EngineStats | null;
  /** Set when the engine is unreachable — drives the top-level error banner. */
  error: string | null;
  loading: boolean;
  refresh: () => void;
}

/**
 * Polls /stats to drive the top bar, plus two of the harder-to-reach states in
 * the design system: engine unreachable (10) and index empty (11). Both are
 * knowable before the user ever taps the orb, which is the point of polling
 * rather than waiting for a failed recognition to reveal them.
 */
export function useEngineStats(): UseEngineStats {
  const [stats, setStats] = useState<EngineStats | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [tick, setTick] = useState(0);

  const refresh = useCallback(() => setTick((n) => n + 1), []);

  useEffect(() => {
    const controller = new AbortController();
    let cancelled = false;

    async function poll() {
      try {
        const next = await fetchStats(controller.signal);
        if (cancelled) return;
        setStats(next);
        setError(null);
      } catch (err) {
        if (cancelled || controller.signal.aborted) return;
        setError(
          err instanceof ApiError
            ? err.message
            : "Can't reach the engine. Check it's running.",
        );
      } finally {
        if (!cancelled) setLoading(false);
      }
    }

    void poll();

    // Polling a backgrounded tab wakes the radio on mobile for a number nobody
    // is looking at. Resume on focus instead, and refresh immediately so the
    // first thing a returning user sees is current.
    const interval = window.setInterval(() => {
      if (!document.hidden) void poll();
    }, POLL_INTERVAL_MS);

    const onVisible = () => {
      if (!document.hidden) void poll();
    };
    document.addEventListener('visibilitychange', onVisible);

    return () => {
      cancelled = true;
      controller.abort();
      window.clearInterval(interval);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [tick]);

  return { stats, error, loading, refresh };
}
