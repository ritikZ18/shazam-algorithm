import { useEffect, useRef } from 'react';
import { Icon } from './Icon';
import { THEMES, type ThemeId } from '../lib/themes';

/**
 * Palette selection.
 *
 * Applies on click with no confirm step: the whole interface repaints instantly,
 * so the preview *is* the feedback. A Save button here would ask people to commit
 * to something they can already see.
 *
 * Each swatch shows all three colours the theme actually uses — ramp mid, ramp
 * dark, and the signal accent — rather than one dot. The signal hue is the part
 * that makes a palette feel different, and a single-colour swatch hides it.
 */
export function ThemePicker({
  open,
  current,
  onSelect,
  onClose,
}: {
  open: boolean;
  current: ThemeId;
  onSelect: (id: ThemeId) => void;
  onClose: () => void;
}) {
  const panelRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    panelRef.current?.focus();
    return () => document.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-end justify-center sm:items-center">
      <button
        type="button"
        aria-label="Close"
        onClick={onClose}
        className="absolute inset-0 bg-brand-900/20 backdrop-blur-[2px]"
      />

      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="theme-picker-title"
        tabIndex={-1}
        className="glass-lg pb-safe relative w-full max-w-md rounded-t-[22px] p-5 outline-none
                   motion-safe:animate-sheet-enter sm:rounded-[22px]"
      >
        <div className="flex items-start justify-between gap-3">
          <div>
            <h2
              id="theme-picker-title"
              className="text-[18px] font-medium text-brand-900"
            >
              Appearance
            </h2>
            <p className="mt-1 text-[13px] text-brand-600">
              Changes everything at once. Pick whichever you want to look at.
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="grid size-11 shrink-0 place-items-center rounded-md text-brand-600 sm:size-9"
          >
            <Icon name="close" size={18} />
          </button>
        </div>

        <div
          role="radiogroup"
          aria-label="Colour theme"
          className="mt-4 grid gap-2"
        >
          {THEMES.map((theme) => {
            const selected = theme.id === current;
            return (
              <button
                key={theme.id}
                type="button"
                role="radio"
                aria-checked={selected}
                onClick={() => onSelect(theme.id)}
                className={`flex items-center gap-3 rounded-lg border px-3 py-3 text-left
                            transition-[background-color,border-color] duration-[120ms]
                            ${
                              selected
                                ? 'border-brand-500 bg-white/70'
                                : 'border-brand-600/15 bg-white/40 hover:bg-white/60'
                            }`}
              >
                {/* Overlapping discs, so the relationship between the three
                    colours is visible rather than three separate chips. */}
                <span className="flex shrink-0 items-center">
                  {theme.swatch.map((colour, i) => (
                    <span
                      key={colour}
                      className="size-6 rounded-full border-2 border-white/80"
                      style={{
                        background: colour,
                        marginLeft: i === 0 ? 0 : -10,
                        zIndex: 3 - i,
                      }}
                    />
                  ))}
                </span>

                <span className="min-w-0 flex-1">
                  <span className="block text-[14px] font-medium text-brand-900">
                    {theme.label}
                  </span>
                  <span className="block truncate text-[12px] text-brand-600">
                    {theme.hint}
                  </span>
                </span>

                {selected && (
                  <span className="grad-brand grid size-5 shrink-0 place-items-center rounded-full text-white">
                    <Icon name="check" size={12} />
                  </span>
                )}
              </button>
            );
          })}
        </div>

        <p className="mt-4 text-[12px] leading-relaxed text-brand-600">
          Every palette keeps the same structure: one colour carries the
          interface, a second fires only on detected peaks and the winning
          histogram bucket. That second colour is what you are really choosing.
        </p>
      </div>
    </div>
  );
}
