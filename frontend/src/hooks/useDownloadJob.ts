import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, fetchJob, startDownload } from '../lib/api';
import type { DownloadFormat, Job } from '../lib/types';

const POLL_INTERVAL_MS = 1000;

export interface UseDownloadJob {
  job: Job | null;
  error: string | null;
  start: (songId: number, format: DownloadFormat) => Promise<string | null>;
  /** Discard the current job and run the whole thing again from scratch. */
  restart: () => Promise<string | null>;
  clear: () => void;
}

/**
 * Drives one download through the engine's job state machine:
 * queued → resolving → downloading → verifying → ready | failed.
 *
 * Polling stops on the terminal states. It would be easy to leave the interval
 * running and let it settle into a no-op, but a phone with a ready download in
 * an open tab would then poll forever.
 */
export function useDownloadJob(
  onUpdate?: (jobId: string, job: Job) => void,
): UseDownloadJob {
  const [job, setJob] = useState<Job | null>(null);
  const [error, setError] = useState<string | null>(null);

  const jobIdRef = useRef<string | null>(null);
  const lastRequestRef = useRef<{ songId: number; format: DownloadFormat } | null>(
    null,
  );
  const onUpdateRef = useRef(onUpdate);
  useEffect(() => {
    onUpdateRef.current = onUpdate;
  }, [onUpdate]);

  const clear = useCallback(() => {
    jobIdRef.current = null;
    setJob(null);
    setError(null);
  }, []);

  const start = useCallback(
    async (songId: number, format: DownloadFormat): Promise<string | null> => {
      setError(null);
      lastRequestRef.current = { songId, format };
      try {
        const { jobId } = await startDownload(songId, format);
        jobIdRef.current = jobId;
        setJob({ id: jobId, songId, format, state: 'queued', progress: 0 });
        return jobId;
      } catch (err) {
        setError(
          err instanceof ApiError ? err.message : "Couldn't start that download.",
        );
        return null;
      }
    },
    [],
  );

  const restart = useCallback(async (): Promise<string | null> => {
    const previous = lastRequestRef.current;
    if (!previous) return null;
    // Clear first so the row visibly resets rather than appearing to jump
    // backwards through the state machine from `failed` to `queued`.
    clear();
    return start(previous.songId, previous.format);
  }, [clear, start]);

  useEffect(() => {
    const jobId = job?.id;
    if (!jobId) return;
    if (job.state === 'ready' || job.state === 'failed') return;

    const controller = new AbortController();
    let cancelled = false;

    const interval = window.setInterval(() => {
      if (document.hidden) return;
      void (async () => {
        try {
          const next = await fetchJob(jobId, controller.signal);
          if (cancelled) return;
          setJob(next);
          onUpdateRef.current?.(jobId, next);
        } catch (err) {
          if (cancelled || controller.signal.aborted) return;
          // A transient poll failure is not a failed download — the job is still
          // running on the engine. Only report it, never mark the job failed.
          setError(
            err instanceof ApiError ? err.message : 'Lost track of that download.',
          );
        }
      })();
    }, POLL_INTERVAL_MS);

    return () => {
      cancelled = true;
      controller.abort();
      window.clearInterval(interval);
    };
  }, [job?.id, job?.state]);

  return { job, error, start, restart, clear };
}
