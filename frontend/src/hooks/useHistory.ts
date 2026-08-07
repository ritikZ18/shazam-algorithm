import { useCallback, useMemo } from 'react';
import { usePersistentState } from './usePersistentState';
import { StorageKeys } from '../lib/storage';
import { newId } from '../lib/format';
import type {
  Confidence,
  DownloadFormat,
  Job,
  JobState,
  Match,
} from '../lib/types';

/**
 * Recognition history, persisted in the browser.
 *
 * Capped rather than unbounded: localStorage is a few megabytes shared across
 * the whole origin, and an entry with its histogram is not small. Fifty is far
 * more than anyone scrolls and leaves plenty of headroom.
 */
const MAX_ENTRIES = 50;

export type HistoryOutcome = 'matched' | 'low-confidence' | 'no-match';

export interface HistoryDownload {
  jobId: string;
  format: DownloadFormat;
  state: JobState;
  progress: number;
  sizeBytes?: number;
  error?: string;
}

export interface HistoryEntry {
  id: string;
  /** Epoch ms. Stored absolute; rendered relative. */
  at: number;
  outcome: HistoryOutcome;
  match: Match | null;
  confidence: Confidence | null;
  download?: HistoryDownload;
}

export interface UseHistory {
  entries: HistoryEntry[];
  add: (entry: Omit<HistoryEntry, 'id' | 'at'>) => string;
  remove: (id: string) => void;
  clear: () => void;
  attachDownload: (id: string, download: HistoryDownload) => void;
  syncJob: (jobId: string, job: Job) => void;
  /**
   * Drop everything this entry accumulated and hand back the match to run
   * again. This is the "start over" action: the previous result and any
   * download attached to it are discarded, so a re-run is genuinely a fresh
   * attempt rather than a refresh of stale state.
   */
  restart: (id: string) => Match | null;
}

export function useHistory(): UseHistory {
  const [entries, setEntries] = usePersistentState<HistoryEntry[]>(
    StorageKeys.history,
    [],
  );

  const add = useCallback(
    (entry: Omit<HistoryEntry, 'id' | 'at'>): string => {
      const id = newId();
      setEntries((prev) => [{ ...entry, id, at: Date.now() }, ...prev].slice(0, MAX_ENTRIES));
      return id;
    },
    [setEntries],
  );

  const remove = useCallback(
    (id: string) => setEntries((prev) => prev.filter((e) => e.id !== id)),
    [setEntries],
  );

  const clear = useCallback(() => setEntries([]), [setEntries]);

  const attachDownload = useCallback(
    (id: string, download: HistoryDownload) => {
      setEntries((prev) =>
        prev.map((e) => (e.id === id ? { ...e, download } : e)),
      );
    },
    [setEntries],
  );

  const syncJob = useCallback(
    (jobId: string, job: Job) => {
      setEntries((prev) =>
        prev.map((e) =>
          e.download?.jobId === jobId
            ? {
                ...e,
                download: {
                  ...e.download,
                  state: job.state,
                  progress: job.progress,
                  ...(job.sizeBytes !== undefined ? { sizeBytes: job.sizeBytes } : {}),
                  ...(job.error !== undefined ? { error: job.error } : {}),
                },
              }
            : e,
        ),
      );
    },
    [setEntries],
  );

  const restart = useCallback(
    (id: string): Match | null => {
      const entry = entries.find((e) => e.id === id);
      if (!entry) return null;

      // Strip the download and the stored confidence so the row visibly returns
      // to a pre-attempt state. Leaving stale telemetry on screen during a re-run
      // is how a user ends up trusting a number from the previous attempt.
      setEntries((prev) =>
        prev.map((e) =>
          e.id === id
            ? { ...e, at: Date.now(), confidence: null, download: undefined }
            : e,
        ),
      );
      return entry.match;
    },
    [entries, setEntries],
  );

  return useMemo(
    () => ({ entries, add, remove, clear, attachDownload, syncJob, restart }),
    [entries, add, remove, clear, attachDownload, syncJob, restart],
  );
}
