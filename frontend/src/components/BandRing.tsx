import { useRef } from 'react';
import { useBandEnergy, DEFAULT_BANDS, type Band } from '../hooks/useBandEnergy';

/**
 * The annulus the bands live in.
 *
 * R_INNER is the resting ring — the line that is there when the mic is off.
 * R_OUTER is where the sonar pulse is born, at the button's edge (inset-0 in a
 * 200-unit viewBox). The arcs fill the space between the two, pinned at the
 * inner edge and growing outward with energy, so the ring reads as a level
 * meter rather than as decoration that happens to pulse.
 */
const R_INNER = 72;
const R_OUTER = 97;
const GAP_DEG = 4;

/**
 * Dash units are normalised to this rather than to the circumference.
 *
 * The arcs change radius as they grow, and a dasharray in user units would make
 * each band's angular span change with its own energy — bands visibly widening
 * and narrowing instead of thickening. pathLength decouples the two: 1000 units
 * is one full turn whatever the radius happens to be this frame.
 */
const PATH_LENGTH = 1000;

/**
 * Fallback radius, used only where CSS geometry properties aren't supported.
 *
 * Firefox does not implement `r` as a CSS property, so the rule that pins the
 * inner edge is dropped there and this attribute stands. The arcs then bloom
 * symmetrically about the annulus midline — different, but still a legible
 * level meter rather than a broken ring.
 */
const R_FALLBACK = (R_INNER + R_OUTER) / 2;

/**
 * Base arc colours, dark to light with rising frequency, so the ring reads as
 * having structure even in silence.
 *
 * Theme tokens rather than hex: the palette is swappable, and literal violet
 * would survive a theme change and leave a violet ring on an orange interface.
 */
const RAMP = [
  'var(--color-brand-700)',
  'var(--color-brand-600)',
  'var(--color-brand-500)',
  'color-mix(in oklab, var(--color-brand-500) 50%, var(--color-brand-400))',
  'var(--color-brand-400)',
  'color-mix(in oklab, var(--color-brand-400) 55%, var(--color-brand-300))',
  'var(--color-brand-300)',
  'color-mix(in oklab, var(--color-brand-300) 60%, white)',
];

/**
 * One arc per logarithmic frequency band, growing outward from the resting ring
 * with that band's live energy and flashing the signal colour when the band
 * clears its frame's threshold.
 *
 * This draws the step that makes the whole algorithm gain-invariant: the
 * extractor takes each band's strongest bin and keeps the ones above the mean of
 * those maxima. Watching the ring tells you which parts of the spectrum are
 * feeding the index, without reading a number.
 *
 * The band count comes from the prop and is never assumed. The band table is a
 * parameter Phase 9 sweeps, and a ring hard-wired to six arcs would be silently
 * wrong the moment that lands.
 */
export function BandRing({
  analyser,
  bands = DEFAULT_BANDS,
  active,
  frozen = false,
}: {
  analyser: AnalyserNode | null;
  bands?: Band[];
  /** False when not listening — the loop stops and the ring rests. */
  active: boolean;
  /** Holds the last reading at reduced opacity, for the resolved state. */
  frozen?: boolean;
}) {
  const group = useRef<SVGGElement>(null);
  useBandEnergy(active ? analyser : null, group, bands);

  const n = Math.max(1, bands.length);
  const gapUnits = (PATH_LENGTH * GAP_DEG) / 360;
  const arcUnits = Math.max(1, PATH_LENGTH / n - gapUnits);
  const showBands = active || frozen;

  return (
    <svg
      viewBox="0 0 200 200"
      className="pointer-events-none absolute inset-0"
      // The -90 belongs here, on the svg, not on each arc: it puts band 0 — the
      // lowest — at twelve o'clock. Applied per-arc it would fight the per-band
      // rotation and land bass at three o'clock.
      style={
        {
          transform: 'rotate(-90deg)',
          '--ring-inner': `${R_INNER}px`,
        } as React.CSSProperties
      }
      aria-hidden
    >
      {/* The resting ring. Always present, so the orb never looks broken when
          the mic is off — and it is the inner wall the bands grow from. */}
      <circle
        cx="100"
        cy="100"
        r={R_INNER}
        fill="none"
        stroke="color-mix(in srgb, var(--color-brand-600) 16%, transparent)"
        strokeWidth={2.5}
      />

      {/* The outer wall, drawn only while listening. This is the line the sonar
          pulse leaves from, held as a faint constant so the annulus has a
          readable edge instead of only existing during a pulse. */}
      <circle
        cx="100"
        cy="100"
        r={R_OUTER}
        fill="none"
        stroke="color-mix(in srgb, var(--color-brand-500) 22%, transparent)"
        strokeWidth={1}
        className="transition-opacity duration-[240ms]"
        style={{ opacity: active ? 1 : 0 }}
      />

      <g
        ref={group}
        fill="none"
        strokeLinecap="round"
        pathLength={PATH_LENGTH}
        strokeDasharray={`${arcUnits} ${PATH_LENGTH - arcUnits}`}
        className="transition-opacity duration-[240ms]"
        style={{ opacity: showBands ? (frozen ? 0.4 : 1) : 0 }}
      >
        {bands.map((band, i) => (
          <circle
            key={`${band[0]}-${band[1]}`}
            cx="100"
            cy="100"
            /* Attribute, not CSS. Where CSS geometry properties are supported
               the rule in keyframes.css overrides this to pin the inner edge;
               where they aren't — Firefox — the arc blooms symmetrically about
               the annulus midline, which is a reasonable degradation rather
               than a broken ring. */
            r={R_FALLBACK}
            pathLength={PATH_LENGTH}
            className="band-arc"
            data-i={i}
            style={
              {
                transform: `rotate(${(i * 360) / n}deg)`,
                // User units, not percentages: an SVG transform-origin inside a
                // viewBox is in the viewBox's coordinate system, and a
                // percentage sends the arcs orbiting off-centre.
                transformOrigin: '100px 100px',
                '--base': RAMP[i % RAMP.length],
              } as React.CSSProperties
            }
          />
        ))}
      </g>
    </svg>
  );
}
