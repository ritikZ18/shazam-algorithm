import { Icon } from './Icon';
import { Button } from './Button';

/**
 * Radius 0 by design: the left border is a single-sided accent, and rounding a
 * single-sided border leaves a visible notch where the stroke meets the corner.
 */
export function ErrorBanner({
  message,
  onRetry,
  onConfigure,
  onDismiss,
}: {
  message: string;
  onRetry?: () => void;
  /** Offered when the failure is "can't reach the engine", which is usually an
   *  address problem rather than something a retry will fix. */
  onConfigure?: () => void;
  onDismiss?: () => void;
}) {
  return (
    <div
      role="alert"
      className="flex items-start gap-3 border-l-[3px] border-[var(--color-bad)]
                 bg-[rgba(239,68,68,0.12)] px-4 py-3"
    >
      <Icon name="alert" size={18} className="mt-0.5 shrink-0 text-[#B91C1C]" />
      <p className="flex-1 text-[13px] leading-snug text-[#B91C1C]">{message}</p>
      <div className="flex shrink-0 items-center gap-1">
        {onConfigure && (
          <Button variant="ghost" size="sm" onClick={onConfigure}>
            Set address
          </Button>
        )}
        {onRetry && (
          <Button variant="ghost" size="sm" onClick={onRetry}>
            Retry
          </Button>
        )}
        {onDismiss && (
          <button
            onClick={onDismiss}
            aria-label="Dismiss"
            className="grid size-8 place-items-center rounded-md text-[#B91C1C] hover:bg-black/5"
          >
            <Icon name="close" size={16} />
          </button>
        )}
      </div>
    </div>
  );
}
