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
}: {
  icon: IconName;
  title: string;
  body: string;
  action?: ReactNode;
  secondary?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center gap-3 px-6 py-10 text-center">
      <span className="grid size-14 place-items-center rounded-full bg-violet-100 text-violet-600">
        <Icon name={icon} size={24} />
      </span>
      <div className="space-y-1">
        <h3 className="text-[18px] font-medium text-violet-900">{title}</h3>
        <p className="mx-auto max-w-[38ch] text-[13px] text-violet-600">{body}</p>
      </div>
      {(action || secondary) && (
        <div className="mt-1 flex flex-wrap items-center justify-center gap-2">
          {action}
          {secondary}
        </div>
      )}
    </div>
  );
}
