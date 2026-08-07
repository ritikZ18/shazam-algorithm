import { Button } from './Button';
import { Chip } from './Chip';
import { bytes, percent } from '../lib/format';
import { downloadFileUrl } from '../lib/api';
import type { DownloadErrorKind, Job } from '../lib/types';

/**
 * Maps the engine's job state machine directly:
 *   queued → resolving → downloading → verifying → ready | failed
 *
 * `verifying` gets its own visible state rather than being folded into
 * `downloading`. It is the Phase 7B step where the downloaded file is
 * fingerprinted and checked against the match that was requested, it takes real
 * time, and naming it is how a user learns the app checks its own work.
 */

const errorCopy: Record<DownloadErrorKind, string> = {
  'geo-blocked': 'Not available in your region. Trying the next source.',
  'no-source':
    'Couldn’t find a matching source recording. The versions found were live or edited.',
  'downloader-stale':
    'The downloader needs updating. Rebuild the engine image to pick up a newer yt-dlp.',
  // Deliberately a warning, not a failure: the verification step caught a wrong
  // recording, which is the system working exactly as designed.
  'verification-rejected':
    'That download was a different recording. Trying the next candidate.',
  'rate-limited': 'Too many requests. Trying again shortly.',
  unknown: 'That download didn’t finish. Try again.',
};

function label(job: Job): string {
  switch (job.state) {
    case 'queued':
      return 'Queued';
    case 'resolving':
      return 'Finding source';
    case 'downloading':
      return `Downloading · ${percent(job.progress)}`;
    case 'verifying':
      return 'Verifying';
    case 'ready':
      return `${job.format} · ${bytes(job.sizeBytes)}`;
    case 'failed':
      return job.error ?? errorCopy[job.errorKind ?? 'unknown'];
  }
}

export function DownloadRow({
  job,
  title,
  onRetry,
}: {
  job: Job;
  title: string;
  onRetry?: () => void;
}) {
  const rejected = job.errorKind === 'verification-rejected';
  const barPercent = Math.round(Math.min(1, Math.max(0, job.progress)) * 100);

  return (
    <div className="glass-md rounded-lg p-3">
      <div className="flex items-center justify-between gap-3">
        <p className="min-w-0 truncate text-[13px] font-medium text-violet-900">{title}</p>

        {job.state === 'ready' ? (
          <Chip tone="success">Ready</Chip>
        ) : job.state === 'failed' ? (
          <Chip tone={rejected ? 'warning' : 'danger'}>
            {rejected ? 'Retrying' : 'Failed'}
          </Chip>
        ) : (
          <span className="shrink-0 text-[11px] font-medium tracking-[0.02em] text-violet-600">
            {label(job)}
          </span>
        )}
      </div>

      {job.state !== 'ready' && job.state !== 'failed' && (
        <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-violet-200">
          {job.state === 'resolving' || job.state === 'queued' ? (
            // No percentage exists yet, so an indeterminate bar is honest where a
            // fake 10% would not be.
            <div className="relative h-full w-full overflow-hidden">
              <div className="absolute inset-y-0 w-1/3 rounded-full bg-violet-400 motion-safe:animate-shimmer" />
            </div>
          ) : (
            <div
              className="h-full rounded-full transition-[width] duration-300"
              style={{
                width: `${barPercent}%`,
                background:
                  job.state === 'verifying'
                    ? '#D946EF'
                    : 'linear-gradient(90deg,#C084FC,#7C3AED,#D946EF)',
              }}
            />
          )}
        </div>
      )}

      {(job.state === 'ready' || job.state === 'failed') && (
        <div className="mt-2 flex items-center justify-between gap-2">
          <p className="min-w-0 flex-1 truncate text-[12px] text-violet-600">
            {label(job)}
          </p>
          {job.state === 'ready' ? (
            <a
              href={downloadFileUrl(job.id)}
              download
              className="inline-flex h-8 min-h-11 shrink-0 items-center rounded-md border
                         border-[rgba(124,58,237,0.25)] bg-white/75 px-3 text-[13px]
                         font-medium text-violet-600 sm:min-h-8"
            >
              Save
            </a>
          ) : (
            onRetry && (
              <Button variant="ghost" size="sm" onClick={onRetry}>
                Try again
              </Button>
            )
          )}
        </div>
      )}
    </div>
  );
}
