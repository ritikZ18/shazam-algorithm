import { useEffect, useRef } from 'react';

/**
 * A band as a pair of **engine** FFT bin indices, half-open.
 *
 * Deliberately the engine's numbers rather than the browser's, so this file can
 * be read side by side with backend-engine/internal/fingerprint/bands.go and the
 * two obviously agree. The conversion to analyser bins happens below.
 */
export type Band = [start: number, end: number];

/** Mirrors referenceBands in internal/fingerprint/bands.go, verified upstream. */
export const DEFAULT_BANDS: Band[] = [
  [0, 10],
  [10, 20],
  [20, 40],
  [40, 80],
  [80, 160],
  [160, 512],
];

/**
 * The engine's analysis parameters, needed to turn its bin indices into Hz.
 * 11025 Hz working rate through a 1024-point window — see config.DefaultDSP.
 */
const ENGINE_RATE = 11025;
const ENGINE_WINDOW = 1024;
const ENGINE_BIN_WIDTH = ENGINE_RATE / ENGINE_WINDOW; // 10.767 Hz

/**
 * Below this the band is treated as silent.
 *
 * Without it, a quiet room drives the mean toward zero and every band starts
 * clearing its own threshold on noise — a ring that strobes on the peak colour
 * with nothing playing.
 */
const SILENCE_FLOOR = 8;

/** Per-frame decay of the peak flash. 0.08 at ~60fps is roughly 200ms. */
const FLASH_DECAY = 0.08;

/**
 * Reads the analyser each frame and writes the result straight into CSS custom
 * properties on the supplied element.
 *
 * No React state. Reconciling N nodes at 60fps to move some stroke widths shows
 * up in a profile immediately, and React has nothing useful to do here — the
 * element identities never change, only their paint.
 *
 * The threshold rule is a reimplementation of the Go extractor: band maxima,
 * keep those above the mean of the maxima. It is **approximate and for display
 * only**. The engine works on audio decimated to 11.025 kHz through a Hann
 * window; this reads a 2048-point analyser over the full 44.1 kHz with its own
 * smoothing, so the two will disagree at the margins. The authoritative
 * peaks/sec figure comes from the engine via useEngineStats and is what the
 * MetricCards display.
 *
 * If they disagree *visibly*, that is worth knowing rather than papering over —
 * it means the analyser's fftSize or smoothing constant has drifted from
 * something representative.
 */
export function useBandEnergy(
  analyser: AnalyserNode | null,
  target: React.RefObject<SVGGElement | null>,
  bands: Band[] = DEFAULT_BANDS,
): void {
  const rafRef = useRef<number | undefined>(undefined);
  const decayRef = useRef<number[]>([]);

  useEffect(() => {
    const el = target.current;
    if (!analyser || !el) return;

    decayRef.current = bands.map(() => 0);

    analyser.fftSize = 2048;
    // Below about 0.6 the ring jitters unpleasantly; above 0.85 it lags the beat.
    analyser.smoothingTimeConstant = 0.75;

    const spectrum = new Uint8Array(analyser.frequencyBinCount);

    // Engine bin -> Hz -> analyser bin. The two grids differ: the engine's bin is
    // 10.77 Hz, the analyser's is sampleRate/fftSize, which at 44.1 kHz is 21.53.
    // Using the engine's indices directly would put every band an octave high.
    const analyserBinWidth = analyser.context.sampleRate / analyser.fftSize;
    const toAnalyserBin = (engineBin: number) =>
      Math.min(
        spectrum.length,
        Math.round((engineBin * ENGINE_BIN_WIDTH) / analyserBinWidth),
      );
    const ranges = bands.map(([lo, hi]) => [toAnalyserBin(lo), toAnalyserBin(hi)]);

    const tick = () => {
      analyser.getByteFrequencyData(spectrum as Uint8Array<ArrayBuffer>);

      // Band maxima — the same reduction the Go extractor performs per frame.
      const maxima = ranges.map(([lo, hi]) => {
        let m = 0;
        for (let i = lo ?? 0; i < (hi ?? 0); i += 1) {
          const v = spectrum[i] ?? 0;
          if (v > m) m = v;
        }
        return m;
      });

      // Adaptive threshold: the mean of the band maxima. This is what makes peak
      // selection invariant to recording gain, and it is the step the ring exists
      // to make visible.
      const mean = maxima.reduce((a, b) => a + b, 0) / Math.max(1, maxima.length);

      maxima.forEach((m, i) => {
        const peaked = m > mean && m > SILENCE_FLOOR;
        const previous = decayRef.current[i] ?? 0;
        // A single-frame boolean lasts 16ms and reads as a flicker; the decay is
        // what turns it into a visible event.
        decayRef.current[i] = peaked ? 1 : Math.max(0, previous - FLASH_DECAY);

        el.style.setProperty(`--e${i}`, (m / 255).toFixed(3));
        el.style.setProperty(`--p${i}`, decayRef.current[i]!.toFixed(3));
      });

      rafRef.current = requestAnimationFrame(tick);
    };

    const stop = () => {
      if (rafRef.current !== undefined) cancelAnimationFrame(rafRef.current);
      rafRef.current = undefined;
    };
    const start = () => {
      stop();
      if (!document.hidden) rafRef.current = requestAnimationFrame(tick);
    };

    start();
    // A lid closed on a listening tab would otherwise burn battery animating
    // something nobody can see.
    document.addEventListener('visibilitychange', start);

    return () => {
      stop();
      document.removeEventListener('visibilitychange', start);
      // Values are deliberately left in place: the resolved state freezes the
      // ring at its last reading rather than snapping to empty.
    };
  }, [analyser, target, bands]);
}
