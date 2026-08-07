import { Icon } from './Icon';
import { integer } from '../lib/format';
import type { EngineStats } from '../lib/types';

/**
 * On mobile the version string and the word "ready" are dropped — the status dot
 * carries the same information in the space available, and the song count is the
 * only number worth the width.
 */
export function TopBar({
  stats,
  online,
  onOpenHistory,
  onOpenSettings,
  onOpenTheme,
  historyCount,
}: {
  stats: EngineStats | null;
  online: boolean;
  onOpenHistory: () => void;
  onOpenSettings: () => void;
  onOpenTheme: () => void;
  historyCount: number;
}) {
  return (
    <header className="glass-sm pt-safe sticky top-0 z-30">
      <div className="mx-auto flex h-14 max-w-6xl items-center gap-3 px-4">
        <span className="grad-brand grid size-7 shrink-0 place-items-center rounded-lg text-white">
          <Icon name="wave" size={16} />
        </span>
        <h1 className="text-[15px] font-medium text-brand-900">Engine</h1>

        <div className="ml-auto flex items-center gap-3 text-[12px] text-brand-600">
          {stats && (
            <span className="font-mono">
              {integer(stats.songs)}
              <span className="ml-1 hidden text-brand-400 sm:inline">songs</span>
            </span>
          )}
          {stats && (
            <span className="hidden font-mono text-brand-400 md:inline">
              {stats.engineVersion}
            </span>
          )}

          {/* The connection indicator is the control for the connection. Tapping
              the thing that reports a state to change that state is where people
              look first, and it saves a settings screen nobody would find. */}
          <button
            type="button"
            onClick={onOpenSettings}
            aria-label={`Engine ${online ? 'connected' : 'unreachable'} — change connection`}
            className="flex min-h-11 items-center gap-1.5 rounded-md px-1 sm:min-h-0"
          >
            <span
              className={`size-2 rounded-full ${
                online ? 'bg-[var(--color-ok)]' : 'bg-[var(--color-bad)]'
              }`}
            />
            <span className="hidden sm:inline">{online ? 'ready' : 'offline'}</span>
          </button>

          {/* The swatch is the affordance: three discs in the current palette
              say "colour lives here" without needing a label or a paintbrush
              icon that could mean half a dozen things. */}
          <button
            type="button"
            onClick={onOpenTheme}
            aria-label="Change colour theme"
            className="grid size-11 place-items-center rounded-md sm:size-9"
          >
            <span className="flex items-center">
              <span className="size-3.5 rounded-full border border-white/70 bg-brand-400" />
              <span className="-ml-1.5 size-3.5 rounded-full border border-white/70 bg-brand-700" />
              <span className="-ml-1.5 size-3.5 rounded-full border border-white/70 bg-signal-500" />
            </span>
          </button>

          <button
            type="button"
            onClick={onOpenHistory}
            aria-label={`History, ${historyCount} ${historyCount === 1 ? 'entry' : 'entries'}`}
            className="relative grid size-11 place-items-center rounded-md text-brand-600 sm:size-9"
          >
            <Icon name="history" size={18} />
            {historyCount > 0 && (
              <span className="absolute top-1 right-1 size-1.5 rounded-full bg-signal-500" />
            )}
          </button>
        </div>
      </div>
    </header>
  );
}
