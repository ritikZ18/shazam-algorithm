/**
 * A telemetry readout.
 *
 * `value` must arrive already formatted — see lib/format. The monospaced face
 * stops digits jittering as a value updates, but that only helps if the digit
 * count is stable too, and rounding in JSX is how `4.800000000000001` reaches
 * the screen.
 *
 * An unmeasured value is an em-dash, never zero. Zero is a measurement, and
 * showing it before anything has been measured is a small lie that makes the
 * idle screen look broken.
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
    <div className="glass-sm rounded-lg px-3 py-2.5">
      <p className="text-[11px] font-medium tracking-[0.02em] text-violet-600">{label}</p>
      <p className="mt-0.5 font-mono text-[21px] leading-none font-medium text-violet-900">
        {value}
        {unit && <span className="ml-0.5 text-[12px] text-violet-400">{unit}</span>}
      </p>
    </div>
  );
}
