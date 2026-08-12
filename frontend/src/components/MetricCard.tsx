/**
 * A telemetry readout, laid out on one line.
 *
 * The stacked version — label above value — cost about 90px of tile to show a
 * single em-dash. Side by side it is 34px and reads the same, which is most of
 * what makes the bento fit in a viewport.
 *
 * `value` must arrive already formatted; see lib/format. The monospaced face
 * stops digits jittering as a value updates, but that only helps if the digit
 * count is stable too, and rounding in JSX is how `4.800000000000001` reaches
 * the screen.
 *
 * An unmeasured value is an em-dash, never zero. Zero is a measurement, and
 * showing it before one exists is a small lie that makes idle look broken.
 */
export function MetricCard({
  label,
  value,
  unit,
}: {
  label: string;
  value: string | number;
  unit?: string;
}) {
  return (
    <div className="flex items-baseline justify-between gap-2">
      <span className="truncate text-[11px] font-medium text-brand-600">{label}</span>
      <span className="shrink-0 font-mono text-[17px] leading-none font-medium text-brand-900">
        {value}
        {unit && <span className="ml-0.5 text-[11px] text-brand-400">{unit}</span>}
      </span>
    </div>
  );
}
