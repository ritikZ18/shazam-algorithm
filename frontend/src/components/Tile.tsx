import type { ReactNode } from 'react';

/**
 * A bento cell.
 *
 * The layout packs tiles of varied size rather than stacking full-width cards,
 * which is what keeps the whole interface inside one viewport. Every tile
 * therefore has to earn its area: a tile holding one number gets one line, not
 * the 90px of padding a generic card would give it.
 *
 * The label sits inside the tile rather than floating above it. On mobile a
 * heading outside its container reads as belonging to whatever is above it, and
 * the section boundaries stop being obvious — which is the specific failure this
 * component exists to fix.
 */
export function Tile({
  label,
  action,
  children,
  className = '',
  padded = true,
  tone = 'glass',
}: {
  label?: string;
  /** Small control shown at the label's trailing edge. */
  action?: ReactNode;
  children: ReactNode;
  className?: string;
  padded?: boolean;
  /** `glass` for content, `flush` when the child paints its own surface. */
  tone?: 'glass' | 'flush';
}) {
  return (
    <section
      className={`relative flex min-w-0 flex-col overflow-hidden rounded-xl
                  ${tone === 'glass' ? 'glass-sm' : ''}
                  ${padded ? 'p-3' : ''}
                  ${className}`}
    >
      {label && (
        <header className="mb-2 flex shrink-0 items-center justify-between gap-2">
          <h2 className="text-[10px] font-semibold tracking-[0.08em] text-brand-600 uppercase">
            {label}
          </h2>
          {action}
        </header>
      )}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">{children}</div>
    </section>
  );
}
