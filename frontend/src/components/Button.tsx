import type { ButtonHTMLAttributes, ReactNode } from 'react';

type Variant = 'primary' | 'ghost' | 'danger';
type Size = 'sm' | 'md' | 'lg';

interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: Variant;
  size?: Size;
  children: ReactNode;
}

/**
 * Sizes are floors, not fixed heights: the accessibility floor is a 44px target
 * on touch, so `sm` and `md` keep their visual height but carry enough padding
 * to stay tappable. A 32px button that is genuinely 32px of hit area is a miss
 * on a phone.
 */
const sizes: Record<Size, string> = {
  sm: 'h-8 min-h-11 sm:min-h-8 px-3 text-[13px]',
  md: 'h-[38px] min-h-11 sm:min-h-[38px] px-4 text-[14px]',
  lg: 'h-11 px-5 text-[15px]',
};

const variants: Record<Variant, string> = {
  primary: 'grad-violet text-white shadow-[0_8px_20px_-8px_rgba(109,40,217,0.7)] hover:brightness-110',
  ghost:
    'bg-white/75 text-violet-600 border border-[rgba(124,58,237,0.25)] hover:bg-white/90',
  danger: 'bg-[var(--color-bad)] text-white hover:brightness-110',
};

export function Button({
  variant = 'primary',
  size = 'md',
  className = '',
  children,
  ...rest
}: ButtonProps) {
  return (
    <button
      // Deliberately never `disabled`: the design system says keep buttons live
      // and respond on click. A disabled button gives a user no way to find out
      // why, and is skipped by keyboard navigation entirely.
      className={`inline-flex items-center justify-center gap-2 rounded-md
                  font-medium transition-[filter,background-color] duration-[120ms]
                  ${sizes[size]} ${variants[variant]} ${className}`}
      {...rest}
    >
      {children}
    </button>
  );
}
