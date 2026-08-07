import type { Match } from '../lib/types';

/** Ranks 2 and below: no glass, no radius, no actions. See MatchCard. */
export function MatchRow({ match }: { match: Match }) {
  return (
    <li className="flex items-center justify-between gap-3 border-b border-violet-600/12 py-2.5">
      <span className="min-w-0 truncate text-[13px] text-violet-700">
        {match.songTitle} · {match.songArtist}
      </span>
      <span className="shrink-0 font-mono text-[13px] text-violet-400">
        {match.score}
      </span>
    </li>
  );
}
