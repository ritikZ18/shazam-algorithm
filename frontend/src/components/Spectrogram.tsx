import { useEffect, useRef } from 'react';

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
}: {
  analyser: AnalyserNode | null;
  active: boolean;
  bars?: number;
  className?: string;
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
        magnitudes = Array.from({ length: bars }, () => 0);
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
            ? '#D946EF' // a detected peak
            : active
              ? '#A78BFA'
              : '#DDD6FE'; // inactive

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
  }, [analyser, active, bars]);

  return (
    <div
      className={`relative overflow-hidden rounded-xl border border-white/80 ${className}`}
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
