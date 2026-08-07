import { useEffect, useRef } from 'react';
import { Icon } from './Icon';
import { BandRing } from './BandRing';

export type OrbState = 'idle' | 'requesting' | 'listening' | 'resolved' | 'blocked';

/**
 * The primary control, and on mobile very nearly the whole screen.
 *
 * Two things move, and both are driven by the microphone rather than by a timer.
 * A fixed pulse looks the same whether the room is silent or the music is loud,
 * which tells the user nothing and is the ambient motion the design system was
 * written to avoid.
 *
 *   BandRing  one arc per logarithmic band, flashing when a band clears its
 *             frame threshold — the adaptive-threshold step, drawn.
 *   The core  scales with overall input level, so a still orb means the engine
 *             is hearing nothing. Worth knowing before waiting ten seconds for
 *             a no-match.
 *
 * The level goes into a CSS custom property from inside a rAF loop, never React
 * state: setting state at 60fps would re-render this subtree, and everything
 * below it, to move one transform.
 */
export function ListenOrb({
  state,
  onToggle,
  analyser,
  size = 'md',
}: {
  state: OrbState;
  onToggle: () => void;
  analyser?: AnalyserNode | null;
  size?: 'sm' | 'md' | 'lg';
}) {
  const listening = state === 'listening';
  const rootRef = useRef<HTMLButtonElement>(null);
  const frameRef = useRef<number | undefined>(undefined);

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;

    if (!analyser || !listening) {
      root.style.setProperty('--level', '0');
      return;
    }

    const bins = new Uint8Array(analyser.frequencyBinCount);
    // Smoothed so the core breathes rather than jitters; the analyser's own
    // smoothing is shared with the ring, which wants to be quicker.
    let smoothed = 0;

    const tick = () => {
      analyser.getByteFrequencyData(bins as Uint8Array<ArrayBuffer>);

      // Weighted to the low half of the spectrum, where music has most of its
      // energy. Averaging the whole range makes the orb barely move.
      const usable = Math.floor(bins.length * 0.45);
      let sum = 0;
      for (let i = 0; i < usable; i += 1) sum += bins[i] ?? 0;
      const level = Math.min(1, sum / usable / 190);

      smoothed += (level - smoothed) * 0.18;
      root.style.setProperty('--level', smoothed.toFixed(3));

      frameRef.current = requestAnimationFrame(tick);
    };

    const stop = () => {
      if (frameRef.current !== undefined) cancelAnimationFrame(frameRef.current);
      frameRef.current = undefined;
    };
    const start = () => {
      stop();
      if (!document.hidden) frameRef.current = requestAnimationFrame(tick);
    };

    start();
    document.addEventListener('visibilitychange', start);

    return () => {
      stop();
      document.removeEventListener('visibilitychange', start);
      root.style.setProperty('--level', '0');
    };
  }, [analyser, listening]);

  const dims =
    size === 'lg'
      ? { outer: 'size-[220px]', mid: 'size-[164px]', core: 'size-[112px]', icon: 40 }
      : size === 'sm'
        ? { outer: 'size-[132px]', mid: 'size-[98px]', core: 'size-[68px]', icon: 24 }
        : { outer: 'size-[176px]', mid: 'size-[132px]', core: 'size-[90px]', icon: 32 };

  return (
    <button
      ref={rootRef}
      type="button"
      onClick={onToggle}
      aria-label={listening ? 'Stop listening' : 'Start listening'}
      aria-pressed={listening}
      style={{ '--level': 0 } as React.CSSProperties}
      className={`group relative grid ${dims.outer} shrink-0 place-items-center rounded-full
                  transition-opacity duration-200
                  ${state === 'requesting' ? 'opacity-60' : ''}
                  ${state === 'blocked' ? 'opacity-45' : ''}`}
    >
      {/* The ring sits between the outer edge and the glass disc. It carries its
          own rest track, so it is present even when idle. */}
      <BandRing
        analyser={analyser ?? null}
        active={listening}
        frozen={state === 'resolved'}
      />

      {listening && (
        <>
          <span
            aria-hidden
            className="absolute inset-0 rounded-full border border-signal-500/35
                       motion-safe:animate-ring motion-reduce:hidden"
          />
          {/* Reduced-motion substitute: the recording state must stay visually
              distinct when nothing is allowed to move. */}
          <span
            aria-hidden
            className="absolute inset-1 hidden rounded-full border-2 border-signal-500/70
                       motion-reduce:block"
          />
        </>
      )}

      <span
        className={`relative grid ${dims.mid} place-items-center rounded-full glass-sm`}
      >
        <span
          data-on={listening}
          className={`grid ${dims.core} place-items-center rounded-full grad-orb text-white
                      shadow-[0_12px_30px_-6px_rgba(var(--shadow-ink)/0.65),inset_0_1px_1px_rgba(255,255,255,0.45)]
                      transition-transform duration-100
                      data-[on=false]:motion-safe:animate-breathe
                      group-active:scale-95`}
          style={
            listening ? { transform: 'scale(calc(1 + var(--level) * 0.09))' } : {}
          }
        >
          <Icon name={listening ? 'stop' : 'microphone'} size={dims.icon} />
        </span>
      </span>
    </button>
  );
}
