/**
 * The available palettes.
 *
 * Every theme keeps the same two-role structure: one brand ramp carrying the
 * interface, and one signal accent that fires only on detected peaks, the
 * winning histogram bucket and live progress. A single-hue scheme reads muted
 * however far saturation is pushed — the second hue is what stops that.
 *
 * The hex values live in styles/theme.css, under `:root[data-theme='…']`. What
 * is here is only what the picker needs to draw itself.
 */

export type ThemeId = 'violet' | 'ember' | 'neon' | 'jade' | 'cobalt';

export interface Theme {
  id: ThemeId;
  label: string;
  /** One line, shown under the label. Says what it feels like, not what it is. */
  hint: string;
  /** [ramp mid, ramp dark, signal] — the picker's swatch. */
  swatch: [string, string, string];
}

export const THEMES: readonly Theme[] = [
  {
    id: 'violet',
    label: 'Violet',
    hint: 'The original. Deep and calm.',
    swatch: ['#A78BFA', '#6D28D9', '#D946EF'],
  },
  {
    id: 'ember',
    label: 'Ember',
    hint: 'Warm orange, rose accents.',
    swatch: ['#FB923C', '#9A3412', '#F43F5E'],
  },
  {
    id: 'neon',
    label: 'Neon',
    hint: 'Cyan and magenta. Futurist.',
    swatch: ['#22D3EE', '#155E75', '#E879F9'],
  },
  {
    id: 'jade',
    label: 'Jade',
    hint: 'Green with amber signal.',
    swatch: ['#34D399', '#065F46', '#F59E0B'],
  },
  {
    id: 'cobalt',
    label: 'Cobalt',
    hint: 'Deep blue, orange signal.',
    swatch: ['#60A5FA', '#1E40AF', '#F97316'],
  },
] as const;

export const DEFAULT_THEME: ThemeId = 'violet';

export function isThemeId(value: unknown): value is ThemeId {
  return typeof value === 'string' && THEMES.some((t) => t.id === value);
}

export function themeById(id: ThemeId): Theme {
  return THEMES.find((t) => t.id === id) ?? THEMES[0]!;
}
