# UI design system — shazam-algorithm

Design handoff for `frontend/`. Everything a build agent needs to produce the
interface without making aesthetic decisions of its own.

**Stack:** Vite + React 19 + TypeScript + Tailwind CSS v4
**Backend:** `github.com/ritikZ18/shazam-algorithm/backend-engine`, Phase 8 HTTP + WebSocket API.

> **Direction: mobile-first.** The original handoff specified Console
> (desktop-first) with mobile deferred. That was inverted on instruction: the
> single-column layout is now the base and the two-column console is the `lg:`
> enhancement. Everything else below stands as written. See §16 for the full list
> of deviations taken during the build.

---

## 1. The brief, stated

This is not a Shazam clone. Shazam hides the algorithm behind one button because
its users don't care how it works. This interface does the opposite: it is a
**recognition engine console**, and the interesting output of the DSP pipeline —
peak density, score separation, the offset histogram spike — is on screen as
first-class UI, not behind a debug flag.

The single job of the main screen: *listen, and show me why you're confident.*

**The signature element is the offset histogram.** It is the one thing on screen
that no other music app has, and it is the visual proof that the algorithm works
— a flat noise floor with one tall spike. Everything else on the page stays quiet
so that spike reads. When you're deciding whether to add something, ask whether
it competes with the histogram. If it does, cut it.

---

## 2. Color

Two hues. Violet carries the whole interface; fuchsia fires **only** on signal
events — detected peaks, the winning histogram bucket, active progress. That
restraint is what makes it read as fresh rather than as a purple theme. A
single-hue violet scheme reads muted no matter how far you push saturation.

```
violet-50   #F5F3FF   page wash
violet-100  #EDE9FE   ambient radial gradients
violet-200  #DDD6FE   inactive histogram bars, dividers
violet-300  #C4B5FD   tertiary text, disabled icons
violet-400  #A78BFA   gradient light stop, secondary numerals
violet-500  #8B5CF6   primary — buttons, active states
violet-600  #7C3AED   primary text on white, icons, labels
violet-700  #6D28D9   gradient dark stop, hover
violet-900  #3B0764   headings, high-emphasis body

fuchsia-500 #D946EF   SIGNAL ONLY — peaks, winning bucket, live progress
fuchsia-600 #C026D3   fuchsia hover

white       #FFFFFF   panel base before opacity
```

Semantic roles, kept deliberately dull so they never fight the violet:

```
success  #10B981  fill    #047857  text    rgba(16,185,129,0.14)  bg
warning  #F59E0B  fill    #B45309  text    rgba(245,158,11,0.14)  bg
danger   #EF4444  fill    #B91C1C  text    rgba(239,68,68,0.12)   bg
```

**Rules.**
- Never use `#000` or a neutral gray for text. Body text is `violet-900`;
  secondary is `violet-600`; hints are `violet-300`. Pure gray next to saturated
  violet reads as dead.
- Fuchsia has a budget: at most **two** fuchsia elements visible at once. If you
  find a third, one of them isn't a signal event.
- Text on a violet fill is always white. Text on a violet *tint* (alpha < 0.2) is
  `violet-700` or darker.
- No dark mode in v1. The white base is the brief. If it's added later, invert
  the surface stack only — the violet ramp stays.

---

## 3. Glass

Three ingredients. Drop any one and the panel collapses back into flat lavender:

1. **Something saturated behind it.** Glass over white is just tint.
2. **`backdrop-filter: blur()`** at 20–46px. Below 16px it reads as a rendering bug.
3. **A 1px `rgba(255,255,255,0.85)` border.** This is the ingredient everyone
   forgets and it is the one that actually produces the glass *edge*.

| Depth | Opacity | Blur | Shadow | Used for |
| --- | --- | --- | --- | --- |
| `glass-sm` | 0.60 | 16px | `0 6px 18px -10px` | Metric cards |
| `glass-md` | 0.55 | 20px | `0 10px 26px -12px` | Match cards, download rows |
| `glass-lg` | 0.55 | 46px | `0 18px 40px -18px` | Result sheet, modals |

Shadow color is always `rgba(76,29,149,α)` — violet ink, never black. Black
shadows under violet go muddy.

### Performance — read this before shipping

`backdrop-filter` forces a repaint of every layer beneath it. A glass panel
sitting over a 60fps spectrogram canvas will cost you frames on mid-range
hardware, and it will be the first thing that makes the app feel cheap.

Mitigations, in order of preference:

1. **Don't overlap the animating canvas.** The panels sit *beside* the
   spectrogram, not on top of it. This is why the desktop layout is two columns.
2. If you must overlap, render the blur backdrop into an offscreen canvas at
   **4–5fps** and composite it.
3. `will-change: backdrop-filter` on panels that animate in; remove it after the
   transition or you pin a layer in memory permanently.
4. Feature-detect and degrade — `@supports not (backdrop-filter: ...)` and
   `prefers-reduced-transparency`, both implemented in `theme.css`.

---

## 4. Typography

Two faces, both variable, both self-hosted (`frontend/public/fonts/`) — no
`fonts.googleapis.com` request on the critical path.

- **Display + UI:** General Sans. Geometric, slightly wide, does not read as
  Inter. Weights 400 / 500 / 600.
- **Numerals + data:** JetBrains Mono, weight 400 / 500. Every number in the
  telemetry panel is monospaced so digits don't jitter as values update. This
  matters more than it sounds — a peak-density readout in a proportional face
  visibly twitches at 20Hz.

Scale (1.25 minor third, base 15px):

```
display   29px / 1.15 / 600 / -0.02em    screen title
h1        23px / 1.25 / 600 / -0.015em   panel heading
h2        18px / 1.35 / 500 / -0.01em    section heading
body      15px / 1.55 / 400              default
small     13px / 1.5  / 400              secondary
caption   11px / 1.4  / 500 / 0.02em     labels above metrics
metric    21px / 1    / 500 / mono       telemetry values
metric-lg 34px / 1    / 500 / mono       hero values
```

Sentence case everywhere. Never title case, never all caps — the caption tracking
already does the work all-caps would.

---

## 5. Space, radius, motion

```
Spacing (4px base):  4  8  12  16  20  24  32  40  56  72
Radius:  sm 8px · md 12px · lg 14px · xl 22px · full 9999px
```

Never round a single-sided border. If a row uses `border-left` as an accent,
radius is 0.

```
duration:  fast 120ms · base 200ms · slow 320ms · ambient 2400ms
easing:    standard  cubic-bezier(0.2, 0, 0.1, 1)
           enter     cubic-bezier(0.05, 0.7, 0.1, 1)
           spring    cubic-bezier(0.34, 1.56, 0.64, 1)   listen orb only
```

Motion is used in exactly three places. Everything else is instant.

1. **The listen orb pulse** while recording — the only ambient animation.
2. **The histogram spike settling** — bars grow from 0 with a 12ms stagger.
3. **The result entering** — translateY(16px) + opacity, 320ms.

`prefers-reduced-motion` collapses all of it. The orb then gets a **static
fuchsia ring** instead of a pulse — the recording state must still be visually
distinct without animation.

---

## 6. Tailwind v4 theme

Implemented verbatim in [`frontend/src/styles/theme.css`](../frontend/src/styles/theme.css)
(tokens, glass classes, page wash, fallbacks) and
[`keyframes.css`](../frontend/src/styles/keyframes.css) (the animations above).

Focus ring, applied globally — the app is keyboard-operable and this must be
visible on glass:

```css
:focus-visible {
  outline: 2px solid #7C3AED;
  outline-offset: 2px;
  border-radius: inherit;
}
```

---

## 7. Layout

**Mobile (base).** One column: orb, spectrogram, telemetry pair, histogram, then
results. The history sheet slides up from the bottom edge.

**Desktop (`lg:` ≥ 1024px).** Two columns — signal left, results right — because
the glass panels must not overlap the animating spectrogram canvas (§3). The
history sheet becomes a right-hand drawer from the same markup.

```
┌──────────────────────────────────────────────────────────────┐
│ TOPBAR   [logo] Engine        1,204 songs · v0.4 · ● ready   │  56px, glass-sm
├───────────────────────────────┬──────────────────────────────┤
│ SIGNAL                        │ RESULTS                      │
│  ◉  Listening                 │  Top matches                 │
│     6.2s buffered             │  ┌────────────────────────┐  │
│  ▁▃▂█▄▆▂█▃▅▁▇▃▂  spectrogram  │  │ Midnight in Tokyo  182 │  │  glass-md
│  ┌──────────┬──────────┐      │  │ Kaori Lane · from 1:24 │  │
│  │ Peak     │ Separa-  │      │  │ [Download]             │  │
│  │ density  │ tion     │      │  └────────────────────────┘  │
│  │   31/s   │   4.8×   │      │  Neon Harbour · Vela     38  │  plain rows
│  └──────────┴──────────┘      │  Slow Static · Ora Bell  21  │
│  Offset histogram             │  Downloads                   │
│  ▁▂▁▂█▂▁▂▁▂▁▂                 │  ┌────────────────────────┐  │
│  ───────────────              │  │ Midnight… ·  verifying │  │
└───────────────────────────────┴──────────────────────────────┘
   minmax(0,1fr)                   minmax(0,1fr)
```

Grid columns must be `minmax(0, 1fr)`, not `1fr` — the default `min-width: auto`
lets long song titles push the column past the container.

---

## 8. Components

`frontend/src/components/`. Each is documented in its own file header; the
non-obvious decisions:

- **`ListenOrb`** — a real `<button>` with `aria-pressed`, not a styled div.
- **`Spectrogram`** — canvas, sized to DPR. A bin below the adaptive threshold
  draws violet; **at or above it draws fuchsia**, so the user literally watches
  which bins became fingerprint peaks. RAF loop stops when not listening and when
  `document.hidden`.
- **`MetricCard`** — values arrive pre-rounded. An unmeasured value is an
  em-dash, never zero: zero is a measurement.
- **`OffsetHistogram`** — the signature element. The winning bucket carries the
  **only glow in the entire design system**, allowed because it is the product's
  thesis. `role="img"` with an `aria-label` stating the outcome in words.
- **`MatchCard` / `MatchRow`** — only the top match gets a card. Ranks 2–5 are
  plain rows: no glass, no radius, no actions. Glass is expensive both visually
  and computationally, and spending it on a rank-4 result devalues rank 1.
- **`DownloadRow`** — maps the job state machine directly. `verifying` gets its
  own visible state rather than being folded into `downloading`: it is the
  Phase 7B fingerprint-the-download step, it takes real time, and naming it is how
  the user learns the app checks its own work.
- **`Button`** — never `disabled`. A disabled button gives the user no way to
  find out why, and is skipped by keyboard navigation entirely.
- **`ErrorBanner`** — radius 0, because the left border is a single-sided accent.
- **`HistorySheet`** — bottom sheet on mobile, right drawer on desktop, one
  markup.

---

## 9. State coverage

Every one of these needs a designed screen. This is the list that separates a
demo from a product, and it's the part most likely to get skipped.

| # | State | Trigger | Treatment |
| --- | --- | --- | --- |
| 1 | Idle | First load, index ready | Orb static, telemetry shows em-dashes not zeros |
| 2 | Mic permission pending | Orb tapped, prompt open | Orb dims to 60%, "Allow microphone access to continue" |
| 3 | Mic denied | `NotAllowedError` | `EmptyState` + browser-settings copy. **Must** include "Use a file instead" — this is the escape hatch |
| 4 | No mic hardware | `NotFoundError` | As 3, but "No microphone found." File upload becomes primary |
| 5 | Listening, < 3s | Buffer under the minimum | Orb pulsing, spectrogram live, no partial results yet |
| 6 | Partial match | WS `partial` frame | Card at 60% opacity + "provisional" chip. A provisional result must never look final |
| 7 | Resolved | WS `result` frame | Full opacity, chip drops, histogram animates in |
| 8 | No match | Stream ends below floor | `EmptyState`: "No match…" Actions: listen again |
| 9 | Low confidence | separation < 2× | `warning` chip: "Low confidence · 1.4× separation". **Never hide the number** |
| 10 | Engine unreachable | Fetch/WS connect fails | `ErrorBanner` with the engine URL, retry on click |
| 11 | Index empty | `stats.songs === 0` | `EmptyState` naming the exact index command |
| 12 | Download resolving | Job `resolving` | Indeterminate shimmer, "Finding source" |
| 13 | Download verifying | Job `verifying` | Fuchsia bar, "Verifying" |
| 14 | Failed, geo-blocked | Typed error | "Not available in your region. Trying the next source." |
| 15 | Failed, no source | Resolver exhausted | "The versions found were live or edited." |
| 16 | Failed, yt-dlp stale | Typed error | "Rebuild the engine image to pick up a newer yt-dlp." |
| 17 | Verification rejected | Download didn't match | **`warning`, not `danger`** — this is the system working, and the copy must say so |
| 18 | Rate limited | HTTP 429 | "Too many requests. Try again in {n}s." |

Never surface raw `yt-dlp` stderr. Every failure maps to one of the sentences
above.

---

## 10. Copy rules

- Sentence case. Contractions. Active voice, verb first.
- Buttons name the action and keep that name through the flow: "Download" →
  toast "Downloaded".
- No "successfully", no "please", no exclamation marks, no "simply" or "just".
- Errors state what happened and what to do, in one or two sentences. No
  "Error:" prefix. No first person — the interface doesn't say "I couldn't".
- Empty states are invitations, not apologies. Never "Nothing here yet."
- Ellipsis means in-progress only: "Listening…". Never for trailing off.
- Say "songs" and "recordings" to users. Say "fingerprints", "hashes", "peaks"
  and "buckets" only in the telemetry panel, where the audience has opted into
  that vocabulary.

---

## 11. Accessibility floor

Non-negotiable, verified before merge.

- Full keyboard operation. Tab order follows visual order.
- Focus rings visible on glass — the global `:focus-visible` handles this; do not
  remove outlines anywhere.
- Recognition results announce via `aria-live="polite"`.
- The histogram carries an `aria-label` stating the conclusion in words.
- Contrast: `violet-600` on white is 5.9:1, `violet-900` is 15.4:1, white on
  `violet-500` is 4.6:1. All pass AA. `violet-300` is decorative only.
- `prefers-reduced-motion` and `prefers-reduced-transparency` both respected.
- Every icon-only control has an `aria-label`. Decorative icons are `aria-hidden`.
- Target size ≥ 44px for anything tappable. On mobile-first this is a floor on
  *every* control, which is why `Button` carries `min-h-11` below `sm:`.

---

## 12. API contract

Base `VITE_ENGINE_URL`, default `http://localhost:5000` — matching the port
`docker-compose.yml` publishes. Types in
[`frontend/src/lib/types.ts`](../frontend/src/lib/types.ts), mirroring
`backend-engine/internal/models`.

```
POST /api/v1/identify              multipart "audio", ≤ 32 MB → { matches, confidence }
GET  /api/v1/stats                 → { songs, fingerprints, ytdlpVersion, engineVersion }
POST /api/v1/songs/{id}/download   { format } → { jobId }
GET  /api/v1/downloads/{jobId}     → Job
GET  /api/v1/downloads/{jobId}/file   streams, supports Range
GET  /healthz  /readyz

WS   /api/v1/stream
→ { "type": "audio",   "data": "<base64 pcm>", "sampleRate": 44100, "channels": 1 }
← { "type": "partial", "matches": [...], "confidence": 0.42 }
← { "type": "result",  "match": {...},   "confidence": 0.91 }
← { "type": "error",   "message": "..." }
```

One hook per concern, in `frontend/src/hooks/`. `useMicrophone` returns errors
**already mapped** to states 3/4 — no component ever sees a `DOMException`.
`useRecognition` owns the socket and applies backpressure with a bounded ring
buffer that drops oldest.

**Fetch every value the telemetry shows from the engine.** Do not compute peak
density or separation client-side — the engine already knows them and two
implementations will drift.

---

## 13. What not to do

- Don't add a fourth colour. Two hues plus dull semantics is the whole scheme.
- Don't put glass over the spectrogram canvas.
- Don't use gray text. `violet-600` is the secondary.
- Don't spend fuchsia on decoration.
- Don't animate anything beyond the three moments in §5.
- Don't add an icon to every label. Icons go on actions and status, not headings.
- Don't compute telemetry client-side.
- Don't show a raw `yt-dlp` error, a stack trace, or a bare HTTP status.
- Don't build a settings page in v1. Exposing DSP parameters before Phase 9's
  sweep has picked defaults invites people to break their own index.

---

## 14. State persistence

Added to the original handoff on instruction: **state is tracked by the browser,
not held in memory.**

- `lib/storage.ts` — versioned `localStorage` envelope. A payload from a
  different schema is discarded rather than migrated; before the shape stabilises
  a half-correct migration is harder to debug than a reset.
- Degrades to an in-memory map when storage is unavailable (Safari private
  browsing throws on write). The history sheet **says so** rather than silently
  promising persistence it is not delivering.
- `usePersistentState` debounces writes, flushes on `visibilitychange` and
  `pagehide` — iOS Safari frequently never fires `beforeunload` — and syncs
  across tabs via the `storage` event.
- History is capped at 50 entries. `localStorage` is a few megabytes shared
  across the origin and an entry with its histogram is not small.

### Refresh from start

Every history entry offers **Identify again**; entries with a download also offer
**Download again**. Both are genuine restarts — the prior result and any attached
job are discarded first, so the row visibly returns to a pre-attempt state.
Leaving stale telemetry on screen during a re-run is how a user ends up trusting
a number from the previous attempt.

Two actions rather than one because "start over" means different things depending
on what the row holds; collapsing them would leave one unreachable.

---

## 15. Build order

Each step should render something you can look at.

1. ✅ Scaffold, `theme.css`, glass classes
2. ✅ `TopBar` + shell + `MetricCard`
3. ✅ `ListenOrb`, three states
4. ✅ `useMicrophone` + worklet + `Spectrogram`
5. ✅ `useEngineStats` → states 10, 11
6. ✅ `useRecognition` + WS → `MatchCard`, `MatchRow`, states 5–9
7. ✅ `OffsetHistogram` with entrance animation
8. ✅ `useDownloadJob` + `DownloadRow`, states 12–17
9. ⬜ Sweep the whole state table against a running engine
10. ⬜ Accessibility pass on a real device
11. ⬜ Responsive verification on a real phone

Steps 1–8 are built and typecheck clean. 9–11 need the Phase 8 API to exist.

---

## 16. Deviations taken during the build

| Deviation | Why |
| --- | --- |
| Mobile-first, not desktop-first | Instructed. Single column is the base, two-column console is `lg:`. |
| Inline SVG icons, not Tabler webfont | The handoff named `ti ti-*` classes, which means an icon webfont — contradicting the same document's rule about no third-party request on the critical path. An icon font also blocks first paint for a dozen glyphs. |
| Worklet in `public/`, not imported | A `?url` import inlined it as a `data:` URI that `addModule()` refuses in several browsers, and would have flipped behaviour silently once the file passed 4 KB. |
| History sheet added | Not in the original component list; required by the persistence instruction. |
| Node 20+ required | Tailwind v4 and Vite 7 both refuse Node 18, which is also EOL. |
| Engine port 5000, not 8080 | The handoff said 8080; `docker-compose.yml` publishes 5000. Compose is the source of truth, so the client follows it. |
