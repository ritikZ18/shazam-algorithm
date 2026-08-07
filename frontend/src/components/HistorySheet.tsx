import { useEffect, useRef } from 'react';
import { Button } from './Button';
import { Chip } from './Chip';
import { EmptyState } from './EmptyState';
import { Icon } from './Icon';
import { mmss, relativeTime } from '../lib/format';
import { isPersistent } from '../lib/storage';
import type { HistoryEntry } from '../hooks/useHistory';

/**
 * Everything the user has identified, read back from the browser.
 *
 * Two restart actions rather than one, because "start over" means different
 * things depending on what the row holds. A matched row can be identified again
 * from scratch; a row that produced a download can have that download re-run.
 * Collapsing them into a single button would leave one of the two unreachable.
 *
 * A bottom sheet on mobile and a right-hand drawer on desktop, from the same
 * markup — the difference is entirely which edge it is pinned to.
 */
export function HistorySheet({
  open,
  entries,
  onClose,
  onIdentifyAgain,
  onDownloadAgain,
  onRemove,
  onClear,
}: {
  open: boolean;
  entries: HistoryEntry[];
  onClose: () => void;
  onIdentifyAgain: (id: string) => void;
  onDownloadAgain: (id: string) => void;
  onRemove: (id: string) => void;
  onClear: () => void;
}) {
  const panelRef = useRef<HTMLDivElement>(null);

  // Escape closes, and focus moves into the panel so a keyboard user is not left
  // tabbing through the page behind it.
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    panelRef.current?.focus();
    return () => document.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div className="fixed inset-0 z-40">
      <button
        type="button"
        aria-label="Close history"
        onClick={onClose}
        className="absolute inset-0 bg-violet-900/20 backdrop-blur-[2px]"
      />

      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-label="Recognition history"
        tabIndex={-1}
        className="glass-lg pb-safe absolute inset-x-0 bottom-0 max-h-[82vh] overflow-y-auto
                   rounded-t-[22px] outline-none
                   sm:inset-y-0 sm:right-0 sm:left-auto sm:max-h-none sm:w-[400px]
                   sm:rounded-t-none sm:rounded-l-[22px]"
      >
        <div className="sticky top-0 flex items-center gap-2 bg-white/60 px-4 py-3 backdrop-blur-xl">
          <h2 className="text-[18px] font-medium text-violet-900">History</h2>
          {entries.length > 0 && (
            <span className="font-mono text-[12px] text-violet-400">
              {entries.length}
            </span>
          )}
          <div className="ml-auto flex items-center gap-1">
            {entries.length > 0 && (
              <Button variant="ghost" size="sm" onClick={onClear}>
                <Icon name="trash" size={14} />
                Clear
              </Button>
            )}
            <button
              type="button"
              onClick={onClose}
              aria-label="Close history"
              className="grid size-11 place-items-center rounded-md text-violet-600 sm:size-9"
            >
              <Icon name="close" size={18} />
            </button>
          </div>
        </div>

        {!isPersistent() && (
          // Promising persistence that is not happening would be the worst
          // possible outcome here, so it is stated plainly.
          <p className="mx-4 mb-2 rounded-md bg-[rgba(245,158,11,0.14)] px-3 py-2 text-[12px] text-[#B45309]">
            Your browser is blocking storage, so this list clears when you close the tab.
          </p>
        )}

        {entries.length === 0 ? (
          <EmptyState
            icon="history"
            title="Nothing identified yet"
            body="Recordings you identify are kept here on this device, so you can come back to them or run them again."
            action={
              <Button variant="ghost" size="sm" onClick={onClose}>
                Start listening
              </Button>
            }
          />
        ) : (
          <ul className="space-y-2 px-4 pt-1 pb-4">
            {entries.map((entry) => (
              <li key={entry.id} className="glass-sm rounded-lg p-3">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <p className="truncate text-[14px] font-medium text-violet-900">
                      {entry.match?.songTitle ?? 'No match'}
                    </p>
                    <p className="mt-0.5 truncate text-[12px] text-violet-600">
                      {entry.match
                        ? `${entry.match.songArtist} · from ${mmss(entry.match.timestamp)}`
                        : 'Nothing in the index matched this recording'}
                    </p>
                  </div>
                  <span className="shrink-0 text-[11px] text-violet-400">
                    {relativeTime(entry.at)}
                  </span>
                </div>

                <div className="mt-2 flex flex-wrap items-center gap-1.5">
                  {entry.outcome === 'low-confidence' && (
                    <Chip tone="warning">Low confidence</Chip>
                  )}
                  {entry.download?.state === 'ready' && (
                    <Chip tone="success">Downloaded</Chip>
                  )}
                  {entry.download?.state === 'failed' && (
                    <Chip tone="danger">Download failed</Chip>
                  )}
                </div>

                <div className="mt-2.5 flex flex-wrap items-center gap-2">
                  {entry.match && (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => onIdentifyAgain(entry.id)}
                    >
                      <Icon name="restart" size={14} />
                      Identify again
                    </Button>
                  )}
                  {entry.match && entry.download && (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => onDownloadAgain(entry.id)}
                    >
                      <Icon name="download" size={14} />
                      Download again
                    </Button>
                  )}
                  <button
                    type="button"
                    onClick={() => onRemove(entry.id)}
                    aria-label={`Remove ${entry.match?.songTitle ?? 'this entry'} from history`}
                    className="ml-auto grid size-11 place-items-center rounded-md text-violet-300
                               hover:text-violet-600 sm:size-8"
                  >
                    <Icon name="trash" size={15} />
                  </button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}
