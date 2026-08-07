import { mmss } from '../lib/format';

/**
 * The signature element, and the visual proof that the algorithm works: a flat
 * noise floor with one tall spike where the query's hashes all agree on the same
 * time offset into the track.
 *
 * Everything else on the screen stays quiet so this reads. The glow on the
 * winning bucket is the only glow in the entire design system — it is allowed
 * because it is the product's thesis.
 */
export function OffsetHistogram({
  buckets,
  winner,
  aligned,
  total,
  offsetMs,
  animate = true,
}: {
  buckets: number[];
  winner?: number;
  aligned?: number;
  total?: number;
  offsetMs?: number;
  animate?: boolean;
}) {
  const max = Math.max(1, ...buckets);
  const winningIndex =
    winner ?? (buckets.length ? buckets.indexOf(max) : -1);

  // A screen-reader user gets the conclusion, not a list of bar heights.
  const summary =
    aligned !== undefined && total !== undefined && offsetMs !== undefined
      ? `Offset histogram: ${aligned} of ${total} hashes aligned at ${mmss(offsetMs)}`
      : 'Offset histogram: no alignment yet';

  return (
    <div className="flex flex-1 flex-col justify-end gap-1.5">
      <div
        role="img"
        aria-label={summary}
        className="flex h-14 min-h-14 items-end gap-[2px] sm:h-16 sm:min-h-16"
      >
        {buckets.map((value, i) => {
          const isWinner = i === winningIndex && value > 0;
          const heightPct = Math.max(4, (value / max) * 100);

          return (
            <div
              key={i}
              className={`flex-1 rounded-t-[2px] ${
                isWinner ? 'grad-signal' : 'bg-brand-200'
              } ${animate ? 'motion-safe:animate-bar-grow' : ''}`}
              style={{
                height: `${heightPct}%`,
                ...(animate ? { animationDelay: `${i * 12}ms` } : {}),
                // The only glow in the design system, allowed because the
                // winning bucket is the product's thesis. Follows the palette.
                ...(isWinner
                  ? {
                      filter:
                        'drop-shadow(0 0 14px color-mix(in srgb, var(--color-signal-500) 60%, transparent))',
                    }
                  : {}),
              }}
            />
          );
        })}
      </div>
      <div className="h-px w-full bg-brand-600/20" />
    </div>
  );
}
