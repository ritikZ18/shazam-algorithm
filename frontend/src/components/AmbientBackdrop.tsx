import { useEffect, useState } from 'react';

/**
 * Three slow-drifting colour fields behind everything.
 *
 * The design system originally allowed motion in exactly three places and this
 * is not one of them. It earns its place by doing a job the static gradient was
 * failing: the glass recipe needs *something saturated behind it* to blur, and
 * without depth back there the panels read as flat lavender rectangles.
 *
 * Cost is the whole design consideration:
 *
 *   - Transform and opacity only. Animating position or size would force layout
 *     on every frame; transforms are handled by the compositor.
 *   - 31-45 second periods. Every frame of movement makes the glass above
 *     recompute its backdrop-filter, which is the most expensive thing on the
 *     page — so the motion is spread thin rather than made snappy.
 *   - Paused when the tab is hidden. Browsers throttle background animation
 *     inconsistently, and on a phone this is battery.
 *   - Gone entirely under prefers-reduced-motion, where the blobs still render
 *     but stop moving, so the glass keeps its backdrop.
 *
 * The colours come from the active palette's --blob-* tokens, so a theme swap
 * carries through without this component knowing any of them.
 */
export function AmbientBackdrop() {
  const [paused, setPaused] = useState(false);

  useEffect(() => {
    const onVisibility = () => setPaused(document.hidden);
    document.addEventListener('visibilitychange', onVisibility);
    onVisibility();
    return () => document.removeEventListener('visibilitychange', onVisibility);
  }, []);

  const state = paused ? 'paused' : 'running';

  return (
    <div
      aria-hidden
      // Fixed rather than absolute so the field does not scroll with content —
      // a backdrop that slides past at reading speed is a distraction, which is
      // exactly the failure mode the no-ambient-motion rule was guarding against.
      className="pointer-events-none fixed inset-0 -z-10 overflow-hidden"
    >
      <div
        className="blob-a absolute -top-[20%] -left-[15%] size-[70vmax] rounded-full
                   motion-reduce:animate-none"
        style={{
          background: 'radial-gradient(circle, var(--blob-a) 0%, transparent 70%)',
          filter: 'blur(60px)',
          willChange: 'transform',
          animationPlayState: state,
        }}
      />
      <div
        className="blob-b absolute -right-[20%] -bottom-[25%] size-[65vmax] rounded-full
                   motion-reduce:animate-none"
        style={{
          background: 'radial-gradient(circle, var(--blob-b) 0%, transparent 70%)',
          filter: 'blur(70px)',
          willChange: 'transform',
          animationPlayState: state,
        }}
      />
      <div
        className="blob-c absolute top-[25%] right-[5%] size-[45vmax] rounded-full
                   motion-reduce:animate-none"
        style={{
          background: 'radial-gradient(circle, var(--blob-c) 0%, transparent 72%)',
          filter: 'blur(55px)',
          willChange: 'transform',
          animationPlayState: state,
        }}
      />
    </div>
  );
}
