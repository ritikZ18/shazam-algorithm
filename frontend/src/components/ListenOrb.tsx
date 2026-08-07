import { useEffect, useRef } from 'react';
import { Icon } from './Icon';

export type OrbState = 'idle' | 'requesting' | 'listening' | 'resolved' | 'blocked';

/**
 * The primary control, and on mobile very nearly the whole screen.
 *
 * The motion is driven by the microphone rather than by a timer. A fixed pulse
 * looks the same whether the room is silent or the music is loud, which tells
 * the user nothing and is the kind of ambient animation that makes an interface
 * feel generated. Reacting to the actual input level makes the orb a readout:
 * if it is not moving, the engine is not hearing anything, and that is worth
 * knowing before waiting ten seconds for a no-match.
 *
 * The level is written to a CSS custom property from inside a rAF loop, never
 * to React state. Setting state at 60fps would re-render this subtree — and
 * everything below it — sixty times a second to move one transform.
 */
export function ListenOrb({
  state,
  onToggle,
  analyser,
  size = 'md',
}: {
  state: OrbState;
  onToggle: () => void;
  /** Drives the reactive scale. Null when the mic is not open. */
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
    // Smoothed so the orb breathes rather than jitters; the analyser's own
    // smoothing is tuned for the spectrogram's bars, which want to be quicker.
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

    const start = () => {
      if (document.hidden) return;
      frameRef.current = requestAnimationFrame(tick);
    };
    const stop = () => {
      if (frameRef.current !== undefined) cancelAnimationFrame(frameRef.current);
      frameRef.current = undefined;
    };

    start();
    const onVisibility = () => (document.hidden ? stop() : start());
    document.addEventListener('visibilitychange', onVisibility);

    return () => {
      stop();
      document.removeEventListener('visibilitychange', onVisibility);
      root.style.setProperty('--level', '0');
    };
  }, [analyser, listening]);

  const dims =
    size === 'lg'
      ? { outer: 'size-[220px]', mid: 'size-[168px]', core: 'size-[116px]', icon: 42 }
      : size === 'sm'
        ? { outer: 'size-[132px]', mid: 'size-[104px]', core: 'size-[74px]', icon: 26 }
        : { outer: 'size-[168px]', mid: 'size-[130px]', core: 'size-[92px]', icon: 32 };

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
      {/* Halo, scaled by input level. Sits furthest out so a loud room pushes
          colour into the surrounding space rather than inflating the button. */}
      <span
        aria-hidden
        className="absolute inset-0 rounded-full transition-[opacity] duration-300"
        style={{
          background:
            'radial-gradient(circle, color-mix(in srgb, var(--color-signal-500) 45%, transparent) 0%, transparent 68%)',
          transform: 'scale(calc(0.82 + var(--level) * 0.5))',
          opacity: listening ? 1 : 0,
        }}
      />

      {listening && (
        <>
          {/* Two rings, offset so one is always mid-flight. */}
          <span
            aria-hidden
            className="absolute inset-0 rounded-full border border-signal-500/45
                       motion-safe:animate-ring motion-reduce:hidden"
          />
          <span
            aria-hidden
            className="absolute inset-0 rounded-full border border-brand-500/35
                       motion-safe:animate-ring-delayed motion-reduce:hidden"
          />
          {/* Reduced-motion substitute: the recording state must stay visually
              distinct when nothing is allowed to move. */}
          <span
            aria-hidden
            className="absolute inset-2 hidden rounded-full border-2 border-signal-500/70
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
          style={{
            // Level scaling only while listening; otherwise the breathe keyframe
            // owns the transform and the two would fight.
            ...(listening
              ? { transform: 'scale(calc(1 + var(--level) * 0.11))' }
              : {}),
          }}
        >
          <Icon name={listening ? 'stop' : 'microphone'} size={dims.icon} />
        </span>
      </span>
    </button>
  );
}
