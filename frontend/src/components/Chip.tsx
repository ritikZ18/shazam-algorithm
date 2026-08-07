import type { ReactNode } from 'react';

type Tone = 'neutral' | 'success' | 'warning' | 'danger' | 'signal';

const tones: Record<Tone, string> = {
  neutral: 'bg-violet-100 text-violet-700',
  success: 'bg-[rgba(16,185,129,0.14)] text-[#047857]',
  warning: 'bg-[rgba(245,158,11,0.14)] text-[#B45309]',
  danger: 'bg-[rgba(239,68,68,0.12)] text-[#B91C1C]',
  signal: 'bg-[rgba(217,70,239,0.14)] text-fuchsia-600',
};

export function Chip({
  tone = 'neutral',
  children,
}: {
  tone?: Tone;
  children: ReactNode;
}) {
  return (
    <span
      className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5
                  text-[11px] font-medium tracking-[0.02em] ${tones[tone]}`}
    >
      {children}
    </span>
  );
}
