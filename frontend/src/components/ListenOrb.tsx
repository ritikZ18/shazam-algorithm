import { Icon } from './Icon';

export type OrbState = 'idle' | 'requesting' | 'listening' | 'resolved' | 'blocked';

/**
 * The primary control, and on mobile very nearly the whole screen.
 *
 * A real <button> with aria-pressed rather than a styled div, so it is
 * keyboard-operable and announces its own on/off state without extra work.
 *
 * The pulse is the only ambient animation in the product. Under reduced motion
 * it is replaced by a static fuchsia ring rather than simply removed — the
 * recording state has to stay visually distinct when nothing is moving, or a
 * user who prefers reduced motion cannot tell whether the mic is live.
 */
export function ListenOrb({
  state,
  onToggle,
  size = 'md',
}: {
  state: OrbState;
  onToggle: () => void;
  size?: 'md' | 'lg';
}) {
  const listening = state === 'listening';
  const label = listening ? 'Stop listening' : 'Start listening';

  const outer = size === 'lg' ? 'size-[240px]' : 'size-[206px]';
  const middle = size === 'lg' ? 'size-[184px]' : 'size-[158px]';
  const inner = size === 'lg' ? 'size-[128px]' : 'size-[110px]';

  return (
    <button
      type="button"
      onClick={onToggle}
      aria-label={label}
      aria-pressed={listening}
      className={`relative grid ${outer} place-items-center rounded-full
                  bg-brand-500/10 transition-[background-color,opacity] duration-200
                  ${state === 'requesting' ? 'opacity-60' : ''}
                  ${state === 'blocked' ? 'opacity-50' : ''}`}
    >
      {listening && (
        <>
          {/* Expanding ring — motion-safe only. */}
          <span
            aria-hidden
            className="absolute inset-0 rounded-full border border-signal-500/40
                       motion-safe:animate-ring motion-reduce:hidden"
          />
          {/* Static substitute under reduced motion. */}
          <span
            aria-hidden
            className="absolute inset-2 hidden rounded-full border-2 border-signal-500/70
                       motion-reduce:block"
          />
        </>
      )}

      <span className={`grid ${middle} place-items-center rounded-full glass-sm`}>
        <span
          data-on={listening}
          className={`grid ${inner} place-items-center rounded-full grad-orb text-white
                      shadow-[0_12px_30px_-6px_rgba(var(--shadow-ink)/0.65),inset_0_1px_1px_rgba(255,255,255,0.45)]
                      data-[on=true]:motion-safe:animate-pulse-orb`}
        >
          <Icon name={listening ? 'stop' : 'microphone'} size={size === 'lg' ? 44 : 38} />
        </span>
      </span>
    </button>
  );
}
