import type { ReactNode } from 'react';
import { Icon, type IconName } from './Icon';

/**
 * Empty states are invitations, not apologies — every one of them carries an
 * action. A dead end with nothing to press is the state users report as "it
 * broke", even when nothing did.
 */
export function EmptyState({
  icon,
  title,
  body,
  action,
  secondary,
  compact = false,
}: {
  icon: IconName;
  title: string;
  body: string;
  action?: ReactNode;
  secondary?: ReactNode;
  /** Tightened for a bento tile, where the generous version wastes the grid. */
  compact?: boolean;
}) {
  return (
    <div
      className={`flex flex-col items-center justify-center gap-2 text-center
                  ${compact ? 'px-3 py-4' : 'px-5 py-7'}`}
    >
      <span
        className={`grid place-items-center rounded-full bg-brand-100 text-brand-600
                    ${compact ? 'size-9' : 'size-12'}`}
      >
        <Icon name={icon} size={compact ? 17 : 21} />
      </span>
      <div className="space-y-0.5">
        <h3
          className={`font-medium text-brand-900 ${compact ? 'text-[14px]' : 'text-[16px]'}`}
        >
          {title}
        </h3>
        <p
          className={`mx-auto max-w-[38ch] text-brand-600 ${
            compact ? 'text-[12px] leading-snug' : 'text-[13px]'
          }`}
        >
          {body}
        </p>
      </div>
      {(action || secondary) && (
        <div className="mt-0.5 flex flex-wrap items-center justify-center gap-2">
          {action}
          {secondary}
        </div>
      )}
    </div>
  );
}
