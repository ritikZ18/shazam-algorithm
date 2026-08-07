import { useEffect, useRef } from 'react';
import { resolveToken } from '../hooks/useTheme';

/**
 * Live frequency display, on canvas rather than DOM nodes.
 *
 * Colour carries the meaning: a bin below the adaptive threshold draws violet, a
 * bin at or above it draws fuchsia. Those fuchsia columns are the bins that
 * became fingerprint peaks, so the user is literally watching the constellation
 * map being built. This is the fuchsia budget being spent well.
 *
 * The RAF loop stops whenever the component is not listening or the tab is
 * hidden. A canvas repainting at 60fps behind a backgrounded tab is pure battery
 * drain, and on mobile that is the difference between a demo and something
 * usable.
 */
export function Spectrogram({
  analyser,
  active,
  bars = 32,
  className = '',
  theme,
}: {
  analyser: AnalyserNode | null;
  active: boolean;
  bars?: number;
  className?: string;
  /** Included only as an effect dependency: canvas cannot read CSS custom
   *  properties, so the palette has to be re-resolved when it changes. */
  theme?: string;
}) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const frameRef = useRef<number | undefined>(undefined);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    // Size the backing store to the device pixel ratio, or the bars are soft on
    // every phone made in the last decade.
    const resize = () => {
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const rect = canvas.getBoundingClientRect();
      canvas.width = Math.max(1, Math.floor(rect.width * dpr));
      canvas.height = Math.max(1, Math.floor(rect.height * dpr));
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    };
    resize();

    const observer = new ResizeObserver(resize);
    observer.observe(canvas);

    const data = analyser ? new Uint8Array(analyser.frequencyBinCount) : null;

    // Resolved once per theme change, never inside the draw loop —
    // getComputedStyle forces a style recalculation, and this runs at 60fps.
    const peakColor = resolveToken('--color-signal-500', '#D946EF');
    const liveColor = resolveToken('--color-brand-400', '#A78BFA');
    const idleColor = resolveToken('--color-brand-200', '#DDD6FE');

    const draw = () => {
      const rect = canvas.getBoundingClientRect();
      const w = rect.width;
      const h = rect.height;
      ctx.clearRect(0, 0, w, h);

      const gap = 3;
      const barWidth = Math.max(2, (w - gap * (bars - 1)) / bars);

      let magnitudes: number[];
      if (analyser && data && active) {
        analyser.getByteFrequencyData(data as Uint8Array<ArrayBuffer>);
        // The engine indexes up to 5kHz, so showing the full Nyquist range wastes
        // most of the width on bins that never become peaks.
        const usable = Math.floor(data.length * 0.45);
        const perBar = Math.max(1, Math.floor(usable / bars));
        magnitudes = Array.from({ length: bars }, (_, i) => {
          let sum = 0;
          for (let j = 0; j < perBar; j += 1) sum += data[i * perBar + j] ?? 0;
          return sum / perBar / 255;
        });
      } else {
        // Idle bars sit at a low resting profile rather than flat. A row of
        // 3px stubs under 90px of empty panel reads as broken; a shallow curve
        // reads as ready, and it shows the user where the signal will appear.
        magnitudes = Array.from({ length: bars }, (_, i) => {
          const t = i / Math.max(1, bars - 1);
          return 0.1 + 0.07 * Math.sin(t * Math.PI * 2.2);
        });
      }

      // Adaptive threshold: peaks are relative to the current frame, exactly as
      // the engine's peak extractor works. A fixed threshold would light up
      // everything in a loud room and nothing in a quiet one.
      const mean = magnitudes.reduce((a, b) => a + b, 0) / bars;
      const peak = Math.max(...magnitudes);
      const threshold = Math.max(mean * 1.6, peak * 0.72, 0.08);

      magnitudes.forEach((m, i) => {
        const barHeight = Math.max(3, m * h);
        const x = i * (barWidth + gap);
        const y = h - barHeight;

        ctx.fillStyle =
          active && m >= threshold
            ? peakColor // a detected peak — the fuchsia budget, well spent
            : active
              ? liveColor
              : idleColor;

        const r = Math.min(2, barWidth / 2);
        ctx.beginPath();
        ctx.roundRect(x, y, barWidth, barHeight, [r, r, 0, 0]);
        ctx.fill();
      });

      frameRef.current = requestAnimationFrame(draw);
    };

    const stop = () => {
      if (frameRef.current !== undefined) cancelAnimationFrame(frameRef.current);
      frameRef.current = undefined;
    };

    const startIfVisible = () => {
      stop();
      if (active && !document.hidden) {
        frameRef.current = requestAnimationFrame(draw);
      } else {
        // Paint one static frame so the panel is never blank, then stop the loop
        // draw() scheduled on its way out.
        draw();
        stop();
      }
    };

    startIfVisible();
    document.addEventListener('visibilitychange', startIfVisible);

    return () => {
      stop();
      observer.disconnect();
      document.removeEventListener('visibilitychange', startIfVisible);
    };
    // `theme` is unused in the body on purpose — it is here so a palette swap
    // tears down the loop and re-resolves the canvas colours.
  }, [analyser, active, bars, theme]);

  return (
    <div
      className={`relative overflow-hidden rounded-md border border-white/80 ${className}`}
      // The saturated layer the glass panels elsewhere need something to blur.
      style={{ background: 'linear-gradient(180deg, rgba(217,70,239,0.10), rgba(109,40,217,0.16))' }}
    >
      <canvas
        ref={canvasRef}
        className="block h-full w-full"
        role="img"
        aria-label={
          active ? 'Live frequency display of the audio being recorded' : 'Frequency display, idle'
        }
      />
    </div>
  );
}
