import { Button } from './Button';
import { Chip } from './Chip';
import { Icon } from './Icon';
import { mmss, round } from '../lib/format';
import type { Confidence, Match } from '../lib/types';

/**
 * Only the top match gets a card; ranks 2 and below are plain rows.
 *
 * That hierarchy is deliberate. Glass is expensive both visually and
 * computationally, and spending it on a rank-four result devalues the rank-one
 * card until the list reads as five equal options — which is the opposite of
 * what a recognition result is.
 */
export function MatchCard({
  match,
  confidence,
  provisional = false,
  onDownload,
  busy = false,
}: {
  match: Match;
  confidence?: Confidence | null;
  provisional?: boolean;
  onDownload?: () => void;
  busy?: boolean;
}) {
  // Separation is the real signal: a high score against a crowded runner-up
  // field means much less than a modest score standing alone.
  const lowConfidence =
    !provisional && confidence != null && confidence.separation < 2;

  return (
    <article
      className={`glass-md rounded-lg p-3.5 motion-safe:animate-sheet-enter
                  ${provisional ? 'opacity-60' : ''}`}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="truncate text-[15px] font-medium text-violet-900">
            {match.songTitle}
          </h3>
          <p className="mt-0.5 truncate text-[12px] text-violet-600">
            {match.songArtist} · from {mmss(match.timestamp)}
          </p>
        </div>
        <span className="grad-violet shrink-0 rounded-full px-2.5 py-1 font-mono text-[12px] font-medium text-white">
          {match.score}
        </span>
      </div>

      {(provisional || lowConfidence) && (
        <div className="mt-2 flex flex-wrap gap-1.5">
          {provisional && <Chip tone="signal">Provisional</Chip>}
          {lowConfidence && confidence && (
            // Never hide the number — a user told "low confidence" with no
            // figure cannot judge whether to trust it.
            <Chip tone="warning">
              Low confidence · {round(confidence.separation)}× separation
            </Chip>
          )}
        </div>
      )}

      <div className="mt-3 flex items-center gap-2">
        <Button
          size="md"
          className="flex-1"
          onClick={onDownload}
          aria-label={`Download ${match.songTitle}`}
        >
          <Icon name="download" size={16} />
          {busy ? 'Starting…' : 'Download'}
        </Button>
      </div>
    </article>
  );
}
