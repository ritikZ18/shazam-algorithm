/**
 * Inline SVG icon set.
 *
 * The design system named Tabler classes (`ti ti-microphone`), which would mean
 * an icon webfont. That contradicts the same document's rule about no
 * third-party request on the critical path, and an icon font blocks first paint
 * for a dozen glyphs. These are drawn inline instead: no network, no FOUT, and
 * `currentColor` means they inherit text colour for free.
 *
 * Decorative by default — `aria-hidden` unless a title is supplied.
 */

import type { SVGProps } from 'react';

export type IconName =
  | 'microphone'
  | 'stop'
  | 'download'
  | 'check'
  | 'close'
  | 'alert'
  | 'history'
  | 'restart'
  | 'music'
  | 'upload'
  | 'trash'
  | 'wave'
  | 'chevron-right';

interface IconProps extends Omit<SVGProps<SVGSVGElement>, 'name'> {
  name: IconName;
  size?: number;
  /** Supplying a title makes the icon meaningful to assistive tech. */
  title?: string;
}

const paths: Record<IconName, React.ReactNode> = {
  microphone: (
    <>
      <rect x="9" y="2" width="6" height="11" rx="3" />
      <path d="M5 10v1a7 7 0 0 0 14 0v-1M12 18v4M8 22h8" />
    </>
  ),
  stop: <rect x="6" y="6" width="12" height="12" rx="2" />,
  download: <path d="M12 3v12m0 0 4-4m-4 4-4-4M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />,
  check: <path d="m4 12 5 5L20 6" />,
  close: <path d="M6 6l12 12M18 6 6 18" />,
  alert: (
    <>
      <path d="M12 3 2 20h20L12 3Z" />
      <path d="M12 10v4M12 17.5v.01" />
    </>
  ),
  history: (
    <>
      <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
      <path d="M3 3v5h5M12 7v5l3 2" />
    </>
  ),
  restart: (
    <>
      <path d="M21 12a9 9 0 1 1-3-6.7L21 8" />
      <path d="M21 3v5h-5" />
    </>
  ),
  music: (
    <>
      <circle cx="7" cy="18" r="3" />
      <circle cx="18" cy="16" r="3" />
      <path d="M10 18V5l11-2v13" />
    </>
  ),
  upload: <path d="M12 21V9m0 0 4 4m-4-4-4 4M4 7V5a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v2" />,
  trash: (
    <>
      <path d="M4 7h16M10 11v6M14 11v6" />
      <path d="M5 7l1 13a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2l1-13M9 7V4h6v3" />
    </>
  ),
  wave: <path d="M2 12h3l2-7 3 14 3-11 2 6 3-4h4" />,
  'chevron-right': <path d="m9 5 7 7-7 7" />,
};

export function Icon({ name, size = 20, title, ...rest }: IconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.75}
      strokeLinecap="round"
      strokeLinejoin="round"
      role={title ? 'img' : undefined}
      aria-hidden={title ? undefined : true}
      aria-label={title}
      {...rest}
    >
      {paths[name]}
    </svg>
  );
}
