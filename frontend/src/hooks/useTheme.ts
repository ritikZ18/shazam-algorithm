import { useCallback, useEffect } from 'react';
import { usePersistentState } from './usePersistentState';
import { DEFAULT_THEME, isThemeId, type ThemeId } from '../lib/themes';

const STORAGE_KEY = 'theme';

/**
 * The selected palette, persisted per device.
 *
 * Applied by stamping `data-theme` on the document element; every colour token
 * is a CSS custom property overridden under that selector, so a swap costs one
 * attribute write and no re-render of anything that does not care.
 *
 * The theme-color meta tag is updated alongside it. On mobile that is the colour
 * of the browser chrome around the page, and leaving it on the old palette makes
 * the swap look half-applied in exactly the place people notice.
 */
export function useTheme(): {
  theme: ThemeId;
  setTheme: (id: ThemeId) => void;
} {
  const [stored, setStored] = usePersistentState<ThemeId>(STORAGE_KEY, DEFAULT_THEME);

  // A value written by an older build, or hand-edited, must not leave the app
  // stamped with a data-theme no stylesheet answers to.
  const theme = isThemeId(stored) ? stored : DEFAULT_THEME;

  useEffect(() => {
    document.documentElement.dataset.theme = theme;

    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      const wash = getComputedStyle(document.documentElement)
        .getPropertyValue('--wash-base')
        .trim();
      if (wash) meta.setAttribute('content', wash);
    }
  }, [theme]);

  const setTheme = useCallback((id: ThemeId) => setStored(id), [setStored]);

  return { theme, setTheme };
}

/**
 * Reads a resolved colour token.
 *
 * Canvas cannot use CSS custom properties, so the spectrogram has to resolve
 * them itself. Call this when the theme changes, not per frame — getComputedStyle
 * forces a style recalculation and this runs inside a 60fps draw loop.
 */
export function resolveToken(name: string, fallback: string): string {
  if (typeof window === 'undefined') return fallback;
  const value = getComputedStyle(document.documentElement)
    .getPropertyValue(name)
    .trim();
  return value || fallback;
}
