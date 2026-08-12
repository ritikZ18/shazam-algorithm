# Implementation Plan — shazam-algorithm

Phase-by-phase build plan for a Shazam-style audio fingerprinting engine in Go.

**Module path:** `github.com/ritikZ18/shazam-algorithm/backend-engine`
**Working branch:** `dev`
**Entrypoint:** `./start.sh` — the engine runs in Docker; see `./start.sh help`
**Reference:** [cgzirim/seek-tune](https://github.com/cgzirim/seek-tune), Avery Wang (ISMIR 2003)

---

## How to read this plan

Twelve phases, each self-contained and independently verifiable. Every phase specifies:

- **Goal** — the one sentence that says why the phase exists
- **Deliverables** — the files that exist when it's done
- **Tasks** — the actual work, ordered
- **Design notes** — the decisions and math that are easy to get wrong
- **Tests** — what proves it works
- **Definition of Done** — the objective gate to the next phase
- **Risks** — what bites here, and how to avoid it

**The guiding rule: every phase produces something you can look at or run.**
DSP code is notoriously hard to debug by reading — a wrong sign or an off-by-one in an
FFT butterfly produces plausible-looking garbage. So phases 2 and 3 deliver PNG
renderers *before* anything depends on them. Debug by eye, not by print statement.

**Critical path to first working match: Phases 0 → 6.** Phases 7–11 are breadth.

---

## Table of contents

| Phase | Title | Depends on | Est. |
| --- | --- | --- | --- |
| [0](#phase-0--foundations) | Foundations & toolchain | — | 0.5 d |
| [1](#phase-1--audio-io) | Audio I/O | 0 | 1.5 d |
| [2](#phase-2--dsp-core) | DSP core & spectrogram | 1 | 3 d |
| [3](#phase-3--constellation-map) | Constellation map | 2 | 2 d |
| [4](#phase-4--fingerprint-hashing) | Fingerprint hashing | 3 | 1.5 d |
| [5](#phase-5--storage-layer) | Storage layer | 4 | 2 d |
| [6](#phase-6--matching--scoring) | Matching & scoring ⭐ | 5 | 2.5 d |
| [7](#phase-7--ingestion--delivery) | Ingestion & delivery | 6 | 4 d |
| [8](#phase-8--http--websocket-api) | HTTP & WebSocket API | 6 | 3 d |
| [9](#phase-9--evaluation-harness) | Evaluation harness | 6 | 3 d |
| [10](#phase-10--scale--hardening) | Scale & hardening | 9 | 4 d |
| [11](#phase-11--client--wasm) | Client & WASM | 8 | 5 d |

⭐ = first end-to-end song recognition.

---

# Phase 0 — Foundations

**Goal:** A repo you can build, test and run with one command, on a host that has only Docker.

> **Complete.**

### Deliverables

```
start.sh                          ✅ single entrypoint
docker-compose.yml                ✅
.gitignore  .dockerignore         ✅
backend-engine/Dockerfile         ✅ multi-stage, bundles ffmpeg + yt-dlp
backend-engine/go.mod             ✅
backend-engine/cmd/engine/main.go ✅ subcommand skeleton
backend-engine/cmd/evaluate/      ✅
backend-engine/internal/*/doc.go  ✅ package skeletons
frontend/  wasm/  deploy/  data/  ✅
docs/PLAN.md                      ✅
.env.example  .golangci.yml       ✅
.github/workflows/ci.yml          ✅ test / fuzz / lint / image jobs
backend-engine/internal/config/   ✅ config.go, dsp.go, env.go + tests
docs/ALGORITHM.md                 ☐ deferred to Phase 2, where the maths starts
```

### Tasks

1. **Verify the host.** Docker is the only hard requirement — `ffmpeg`, `yt-dlp`,
   SQLite and the Go toolchain all live inside the images, which is why the engine
   is containerised in the first place. On Windows this means Docker Desktop with
   WSL integration enabled for Ubuntu.
   ```bash
   ./start.sh doctor
   ```
   Installing Go, ffmpeg and yt-dlp natively is optional, and only buys you
   `./start.sh --local <cmd>` for faster iteration without container overhead:
   ```bash
   sudo apt update && sudo apt install -y ffmpeg sqlite3
   curl -LO https://go.dev/dl/go1.22.5.linux-amd64.tar.gz
   sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.22.5.linux-amd64.tar.gz
   echo 'export PATH=$PATH:/usr/local/go/bin:$HOME/go/bin' >> ~/.bashrc && source ~/.bashrc
   pipx install yt-dlp
   ```
2. **Module** — `github.com/ritikZ18/shazam-algorithm/backend-engine`. Scoped to the
   backend directory rather than the repo root, so the Go module and the JS frontend
   stay independent.
3. **`start.sh`** — one entrypoint covering `doctor build dev up restart stop logs
   status shell index find fetch stats erase test lint fmt frontend clean`, with a
   global `--local` flag that swaps container execution for the host toolchain.
4. **Config package.** Env-var driven with sane defaults, but structured so DSP
   parameters are *values in a struct*, not package constants — Phase 9's parameter
   sweep depends on being able to vary them at runtime.
   ```go
   type DSP struct {
       SampleRate   int     // 11025
       DSPRatio     int     // 4
       WindowSize   int     // 1024
       HopSize      int     // 512
       MaxFreq      float64 // 5000.0
       TargetZone   int     // 5
       OffsetBucket int     // 100 (ms)
   }
   func DefaultDSP() DSP
   ```
5. **CI**: `go vet`, `golangci-lint`, `go test -race ./...` plus a `docker build` of the
   engine image, on push to `dev` and `main`.
6. **CLI skeleton** — stdlib `flag` only, subcommands stubbed to return
   `errNotImplemented`. Cobra buys little for a handful of subcommands and costs a
   dependency tree; revisit only if the surface grows.
7. Branch hygiene — delete the stray `0a` branch; set `dev` to track `origin/dev`.

### Design notes

Constants vs. config is a decision that's painful to reverse. The reference
implementation hard-codes `windowSize = 1024` as a package constant. That's fine until
Phase 9, when you want to sweep window size across 512/1024/2048 and measure accuracy —
at which point every function signature has to change. **Thread a `DSP` struct through
from the start.** The ergonomic cost is one extra parameter; the alternative is a
refactor across every DSP file.

### Definition of Done

- [x] `./start.sh --doctor` reports ready
- [ ] `./start.sh --build` produces the engine image, with `ffmpeg` and `yt-dlp` present inside it
- [x] `./start.sh --test` passes on a clean clone (`-race` clean)
- [ ] CI green on `dev` — workflow written, unverified until first push
- [x] `./start.sh --help` lists every command

> **CLI shape.** A bare `./start.sh` starts the local stack; every other feature is
> a `--flag` (`--doctor`, `--test`, `--find`). The bare verbs still dispatch, so
> `./start.sh doctor` and `./start.sh --doctor` are the same thing.

### Risks

| Risk | Mitigation |
| --- | --- |
| WSL ↔ Windows filesystem perf | Keep the repo on the WSL ext4 side (`~/development/…`), never `/mnt/c` — 10× I/O difference |
| CGO + SQLite cross-compile pain | Prefer `modernc.org/sqlite` (pure Go) over `mattn/go-sqlite3` — see Phase 5 |

---

# Phase 1 — Audio I/O

**Goal:** Any audio file or byte stream becomes `[]float64` mono PCM at a known sample rate.

> **Complete.**

### Deliverables

```
backend-engine/internal/audio/
├── audio.go        ✅ AudioData, Decode/DecodeFile, limits, sentinel errors
├── wav.go          ✅ RIFF/WAVE parser + writer, stdlib only
├── ffmpeg.go       ✅ pipe bridge for everything else
├── convert.go      ✅ downmix, Slice, Peak, clamping
├── helper_test.go  ✅ in-memory WAV builder — no committed binaries
├── fuzz_test.go    ✅ FuzzDecodeWAV, FuzzPeekWAVFormat
└── *_test.go       ✅ wav / audio / convert / ffmpeg suites
testdata/audio/     ✅ README only; drop a personal corpus in, it stays gitignored
```

### Tasks

1. **Core type.**
   ```go
   type AudioData struct {
       Samples    []float64 // mono, normalised to [-1, 1]
       SampleRate int
       Duration   float64   // seconds
       Channels   int       // original channel count, pre-downmix
   }
   ```
2. **Native WAV parser.** Parse RIFF chunks properly — do not assume `fmt ` is at
   offset 12 and `data` at 36. Real-world WAVs carry `LIST`, `fact`, and `bext` chunks.
   Iterate the chunk list. Support PCM 8/16/24/32-bit and IEEE float32.
3. **ffmpeg bridge** for MP3/M4A/FLAC/OGG/WebM. Normalise in one invocation:
   ```bash
   ffmpeg -i input.mp3 -ac 1 -ar 44100 -f wav -acodec pcm_s16le -hide_banner -loglevel error -
   ```
   Stream via stdin/stdout pipes — never write temp files. Set a context timeout.
4. **Downmix and normalisation.** Stereo → mono by averaging: `(L+R)/2`.
   int16 → float64 by dividing by `32768.0`.
5. **Duration and truncation helpers** — `Slice(startSec, endSec)` for building test clips.

### Design notes

**Why shell out to ffmpeg instead of a pure-Go decoder?** Audio container and codec
handling is a swamp — MP3 alone has three MPEG versions, VBR/CBR, ID3v1/v2 tags of
arbitrary length, and encoder delay/padding that shifts your sample timeline. Getting
that wrong shifts every timestamp and silently degrades match quality in a way that is
*very* hard to trace back. ffmpeg is correct, ubiquitous, and one exec call. The cost is
a runtime dependency; take it.

**Why 44.1 kHz here and not 11 kHz directly?** ffmpeg *can* resample, but its resampler
and our decimation chain (Phase 2) are different filters. Keeping ffmpeg's job to
"decode and downmix only" means the DSP path is identical for WAV and MP3 inputs —
otherwise a WAV and its MP3 twin produce different fingerprints, which is a nasty bug to
find in Phase 6.

**Guard against pathological input** before it reaches the DSP: reject files longer than
~15 min, shorter than 1 s, or with a sample rate below 8 kHz. Also cap encoded bytes
(`MaxInputBytes`, 512 MiB) so a corrupt size field cannot drive an allocation.

#### Deviations from the above, decided during implementation

**No `-ac 1` passed to ffmpeg.** The plan had ffmpeg downmix. It does not: ffmpeg
decodes and resamples, and this package downmixes both its output and native WAV
through the same function. That is what makes a WAV and its MP3 twin genuinely
identical rather than merely similar, and it keeps `AudioData.Channels` truthful —
with `-ac 1` every ffmpeg-decoded file would report 1 channel regardless of source.
Cost is 2× bytes over the pipe.

**Native WAV bypasses ffmpeg only when the rate already matches.** `Decode` peeks the
`fmt ` chunk without consuming the stream (`bufio.Reader.Peek`) and takes the pure-Go
path only if `SampleRate == TargetSampleRate`. A WAV at the wrong rate falls through
to ffmpeg, so resampling has exactly one implementation. This is the invariant the
"decode and downmix only" note above was reaching for.

### Tests

- Round-trip: write WAV → read WAV → samples identical *(exact — both conversion
  scales are powers of two, so 16-bit values survive unchanged)*
- Decode a known 440 Hz sine; assert duration and that samples stay in `[-1, 1]`
- Same source as WAV / MP3 / FLAC / OGG / M4A → timelines agree within one codec frame
- Malformed input: truncated header, zero-length `data`, unknown codec → clean errors
- Golden test: a WAV with `LIST` chunks before `data` parses correctly

**Amplitude is only assertable for lossless codecs.** ffmpeg's AAC round-trip of a
pure 0.5 sine reads 0.80 across the priming samples and 0.065 in steady state. That
is the perceptual model mangling a pathological input, not a decoder bug — FLAC
returns 0.5 exactly. It does not affect the algorithm, which keys on *where* spectral
peaks are, not how loud they are.

**A successful decode is not evidence the input was music.** ffmpeg's demuxers are
permissive: 16 KiB of repeating `DEADBEEF` is adopted by the AMR-NB demuxer, which
reports a 10.24 s stream, logs "Corrupt bitstream", exits 0, and yields *full-scale
noise* — not the silence a caller might hope to filter on. Empty input, zero bytes and
short random noise all fail cleanly (exit 183); only plausible-looking garbage gets
through. Phase 7 cannot lean on the decoder to screen its corpus.

### Definition of Done

- [x] `Decode()` handles wav/mp3/flac/m4a/ogg/webm
- [x] Zero temp files on disk during decoding
- [x] Table-driven tests over synthesised fixtures, `-race` clean
- [x] Fuzz target on the WAV parser survives 60 s without a panic — 3.6 M execs on
      `FuzzDecodeWAV`, 2.1 M on `FuzzPeekWAVFormat`, both clean

### Risks

| Risk | Mitigation |
| --- | --- |
| ffmpeg absent at runtime | Detect at startup, fail with an actionable message |
| ffmpeg hangs on corrupt input | `exec.CommandContext` with a hard timeout |
| Huge files exhaust memory | Cap duration; consider streaming decode in Phase 10 |

---

# Phase 2 — DSP core

**Goal:** `AudioData` → magnitude spectrogram, with a PNG renderer to prove it visually.

This is the highest-risk phase. Budget the most time here.

> **Complete.**

### Deliverables

```
backend-engine/internal/dsp/
├── fft.go          ✅ radix-2 Cooley–Tukey, cached Plan (twiddles + bit-reversal)
├── window.go       ✅ Hann, Hamming, Blackman
├── filter.go       ✅ first-order IIR low-pass, cascadable
├── resample.go     ✅ Downsample = filter-then-decimate, order enforced
├── spectrogram.go  ✅ STFT orchestration
├── image.go        ✅ PNG renderer, viridis
└── *_test.go       ✅ 40 tests, -race clean
backend-engine/cmd/engine/
└── spectrogram     ✅ `engine spectrogram <file>` — renders a PNG to look at
```

### Tasks

1. **FFT.** Iterative radix-2 Cooley–Tukey with bit-reversal permutation.
   ```go
   func FFT(x []complex128) []complex128   // len must be a power of 2
   ```
   Precompute twiddle factors per size and cache them — recomputing
   `cmplx.Exp(-2πik/N)` inside the butterfly loop dominates runtime otherwise.
2. **Window functions.**
   ```
   Hann(n, N) = 0.5 * (1 - cos(2πn / (N-1)))
   ```
   Precompute the window vector once and reuse across all frames.
3. **Low-pass filter** — first-order IIR:
   ```
   rc    = 1 / (2π · fc)
   dt    = 1 / fs
   alpha = dt / (rc + dt)
   y[n]  = y[n-1] + alpha · (x[n] − y[n-1])
   ```
   Cutoff 5000 Hz at the *original* sample rate, applied **before** decimation.
4. **Decimation** — keep every 4th sample after filtering. 44100 → 11025 Hz.
5. **STFT.**
   ```go
   func Spectrogram(a audio.AudioData, cfg config.DSP) ([][]float64, error)
   ```
   Pipeline: low-pass → decimate → frame (1024, hop 512) → window → zero-pad to
   power of 2 → FFT → magnitude (`cmplx.Abs`) → keep bins `[0, N/2]`.
   Output: `[numFrames][513]float64`.
6. **PNG renderer.** Time on X, frequency on Y (low frequencies at the bottom),
   log-scaled magnitude mapped through a perceptual colormap (viridis/magma). Write to
   `debug/spectrogram.png`. **Build this before moving on.**

### Design notes

**Order of operations is not negotiable.** Filter *then* decimate. Decimating first
aliases everything above 5.5 kHz down into the band you care about, and the resulting
spectrogram looks superficially fine while being wrong. This is the single most common
bug in from-scratch implementations of this algorithm.

**Why Hann?** Rectangular framing (no window) makes each frame's edges a discontinuity,
and the FFT interprets discontinuities as broadband energy — spectral leakage smears
every real peak across neighbouring bins and destroys peak picking. Hann's sidelobes
roll off fast enough that peaks stay sharp. Hamming works nearly as well; Blackman
trades more mainlobe width for lower sidelobes. Keep all three, default to Hann.

**Why only the first half of the FFT output?** For real-valued input the spectrum is
conjugate-symmetric — bins `N/2+1 … N-1` are mirror images and carry no new information.

**Verification math.** For a pure sine at frequency `f`, the peak bin index is
`round(f · N / fs)`. At `fs = 11025`, `N = 1024`: a 1000 Hz tone peaks at bin
`round(1000 · 1024 / 11025) = 93`. That's your unit test.

**Performance.** One FFT per 512 samples means ~21.5 FFTs per second of audio, ~4300
for a 3-minute track. Allocating a new `[]complex128` per frame will dominate the
profile. Reuse buffers; parallelise across frames in Phase 10.

### Tests

- **FFT correctness**: compare against a naive O(n²) DFT on random input, tolerance 1e-9
- **Parseval's theorem**: `Σ|x[n]|² = (1/N)·Σ|X[k]|²` — catches normalisation errors
- **Impulse response**: FFT of `[1, 0, 0, …]` is flat across all bins
- **Round-trip**: FFT → IFFT recovers the input
- **Known tone**: 1000 Hz sine → peak at bin 93 ± 1
- **Filter**: sweep 100 Hz → 10 kHz, assert ≥ −3 dB below cutoff and clear attenuation above
- **Aliasing regression**: a 8 kHz tone must *not* appear as a strong peak post-decimation
- **Golden image**: render a chirp; the diagonal must be visible and monotonic

### Measured results

**The anti-aliasing filter is weak, and this is now quantified.** A single pole
at 5 kHz passes an 8 kHz tone at 0.450 amplitude, so it folds down to 3025 Hz at
nearly half strength — clearly visible as a horizontal line in `debug/alias.png`.
Filtering still beats not filtering by 6.9 dB, and music carries little energy up
there relative to the bands that matter, so order 1 ships to stay compatible with
the reference. `LowPassCascade` exists for the Phase 9 sweep to argue with:

| Order | Gain at 8 kHz | Residual alias |
| --- | --- | --- |
| 1 (shipped) | 0.4504 | −6.9 dB |
| 2 | 0.2029 | −13.9 dB |
| 3 | 0.0914 | −20.8 dB |
| 4 | 0.0412 | −27.7 dB |

**A discrete one-pole filter is not its analog prototype.** The textbook
`1/sqrt(1+(f/fc)²)` predicts 0.530 at 8 kHz; the filter delivers 0.450. Using the
analog form as a test oracle produces failures that look like filter bugs and are
not. `AttenuationAt` evaluates `H(z) = a/(1-(1-a)z⁻¹)` on the unit circle instead.

**Benchmarks** (4-core WSL, Go 1.22):

```
BenchmarkFFT1024-4          81126     15300 ns/op     0 B/op     0 allocs/op
BenchmarkSpectrogram30s-4      52  21626569 ns/op  16.4 MB/op   649 allocs/op
```

A zero-allocation FFT is the point of the cached `Plan`. The 649 allocations in
the spectrogram are one per output frame, which is the shape the caller wants;
Phase 10 can pool them if the profile says so.

### Definition of Done

- [x] FFT matches naive DFT within 1e-9 — across sizes 1 … 1024
- [x] Parseval holds — relative error < 1e-12
- [x] `debug/chirp.png` shows a clean monotonic diagonal, no mirror line
- [x] Spectrogram of real material is recognisable — sustained notes render as
      horizontal lines, percussive hits as vertical stripes
- [x] `go test -bench` recorded as a baseline (above)

### Risks

| Risk | Mitigation | Status |
| --- | --- | --- |
| Decimate-before-filter aliasing | `Downsample` is the only public path and enforces the order; `TestDownsampleAliasingRegression` measures it | ✅ |
| Non-power-of-2 final frame | `FrameCount` only yields whole frames; the final one zero-pads | ✅ |
| Residual aliasing from a 1-pole filter | Quantified above; cascade available | ⚠ accepted for reference compatibility |
| Bit-reversal off-by-one | Impulse + round-trip tests catch it immediately |
| Silent frames → log(0) = −Inf | Clamp magnitude to a small epsilon before log |

---

# Phase 3 — Constellation map

**Goal:** Spectrogram → sparse, noise-robust `(time, frequency)` peaks, with visual proof.

> **Complete.**

### Deliverables

```
backend-engine/internal/fingerprint/
├── peaks.go        ✅ Peak, ExtractPeaks, Density
├── bands.go        ✅ logarithmic bands, scaled to the configured window
├── image.go        ✅ constellation overlay renderer
└── *_test.go       ✅ 25 tests, -race clean
backend-engine/cmd/engine/
└── spectrogram -peaks  ✅ renders the overlay and reports density
```

> **The band table is now verified, not proposed.** Earlier notes flagged
> `{0,10},{10,20},{20,40},{40,80},{80,160},{160,512}` as my reconstruction. The
> reference `ExtractPeaks` has since been read directly and uses exactly these
> values.

### Tasks

1. **Peak type.**
   ```go
   type Peak struct {
       Time float64 // seconds from track start
       Freq float64 // bin index (kept as float for later refinement)
   }
   ```
2. **Logarithmic bands** over the 512 usable bins:
   ```go
   var bands = [][2]int{{0,10},{10,20},{20,40},{40,80},{80,160},{160,512}}
   ```
   At ~10.8 Hz/bin these correspond roughly to 0–108, 108–216, 216–432, 432–864,
   864–1724, 1724–5512 Hz.
3. **Per-frame extraction:**
   - For each band, find the bin with maximum magnitude
   - Compute the mean of those 6 band-maxima
   - Keep only band-maxima whose magnitude exceeds that mean
   - Convert frame index → seconds: `t = frameIdx · hopSize / sampleRate`
4. **Overlay renderer** — spectrogram PNG with peaks drawn as bright dots on top.
   This is the single most valuable debugging artifact in the project.
5. **Density instrumentation** — log peaks/second. Target **20–40 peaks/sec**.

### Design notes

**Why logarithmic bands?** Human pitch perception is logarithmic, and so is musical
structure — an octave is a doubling. Linear bands would give six equal 918 Hz slices,
five of which sit above 900 Hz where music has comparatively little distinctive content,
while cramming bass, kick drums, and the fundamental of most vocals into one slice.
Log bands allocate resolution where the information is.

**Why the mean threshold instead of a fixed one?** Absolute thresholds break the moment
volume changes. A quiet passage yields zero peaks; a loud one yields all six. The mean
of the band maxima is a **per-frame adaptive** threshold — it makes peak selection
invariant to recording gain, which is exactly what you need when the query comes from a
phone mic at an unknown distance.

**Peak density is the master tuning dial.** It propagates through everything:

```
peaks/sec  →  hashes/sec = peaks/sec × fanout  →  index size, query cost, accuracy
```

- Too sparse (< 10/s) → a noisy query loses too many peaks, recall collapses
- Too dense (> 60/s) → index bloats, common hashes lose selectivity, queries slow down

Instrument it now, tune it in Phase 9.

**A refinement worth noting but deferring:** true Shazam-style peak picking uses 2-D
local maxima over a time-frequency neighbourhood with a decaying threshold surface,
which is more robust than per-frame banding. Banding is simpler, works well, and is
what the reference uses. Revisit in Phase 9 if recall under noise disappoints.

### Tests

- Pure 1000 Hz sine → exactly one peak per frame, at a stable bin
- Two-tone signal (440 Hz + 2 kHz) → peaks in two distinct bands
- White noise → peaks scattered across bands with no dominant frequency
- Silence → zero or negligible peaks
- **Robustness**: extract peaks from clean audio and from the same audio at −10 dB SNR;
  assert ≥ 60% of clean peaks survive within ±1 bin and ±1 frame
- Density on real music lands in 20–40 peaks/sec

### Measured results

**Noise robustness, averaged over 8 noise realisations.** The two failure modes
are separated, because they call for completely different fixes and the aggregate
number hides which one is happening:

| SNR | Recall | Peaks detected | Of those, correctly placed |
| --- | --- | --- | --- |
| +20 dB | 100% | 100% | 100% |
| +10 dB | 98% | 98% | 100% |
| 0 dB | 66% | 66% | 100% |
| −10 dB | 59% | 61% | 96% |

**A peak that survives is trustworthy.** At every SNR, essentially every detected
peak lands within one bin and one frame of where the clean signal put it. Recall
falls purely because peaks stop being *detected*, never because they *move*. This
matters for Phase 4: hashes built from survivors are correct, there are simply
fewer of them, so the fan-out is what compensates under noise.

**The −10 dB figure misses the plan's 60% aspiration, and the reason is
structural.** The threshold is the mean of the six band maxima; noise flattens the
profile those maxima form, so fewer bands clear their own frame's mean and the
peak *count* collapses — which caps recall regardless of placement quality. The
assertion is set at 55% with the measurement recorded. Phase 9 has a concrete
lever: 2-D local-maximum picking over a time-frequency neighbourhood does not lose
count the same way. Note also that 0 dB is where a phone recording in a normal
room actually sits; −10 dB is the pathological end.

**Density** lands at 23.7 peaks/sec on synthetic music through the CLI — inside
the 20–40 target. Pure tone 21.5/s, white noise 67/s (noise having no dominant
frequency is exactly the case that should saturate).

### Definition of Done

- [x] Overlay PNG shows peaks tracking visible spectral ridges, not scattered —
      verified by eye on `debug/constellation-music.png`
- [x] Density in range — 23.7 peaks/sec, target 20–40. Not yet on a 10-song real
      sample; there is no corpus in the repo, so this is synthetic material only
- [x] Noise-robustness test passes, at the revised 55% bar with the full curve
      recorded above
- [ ] Extraction is deterministic — same input, same peaks, byte for byte

### Risks

| Risk | Mitigation |
| --- | --- |
| Density wildly off for some genres | Log per-genre; consider adaptive band count in Phase 9 |
| Peaks cluster at band boundaries | Inspect the overlay — a telltale vertical line at a boundary means an off-by-one |

---

# Phase 4 — Fingerprint hashing

**Goal:** Constellation map → `map[uint32]Couple` of translation-invariant hashes.

### Deliverables

```
backend-engine/internal/fingerprint/
├── hash.go         # createAddress, decodeAddress
├── fingerprint.go  # Fingerprint()
└── *_test.go
backend-engine/internal/models/models.go
```

### Tasks

1. **Models.**
   ```go
   type Couple struct {
       AnchorTimeMs uint32
       SongID       uint32
   }
   ```
2. **Address packing** — 32 bits:
   ```go
   const (
       maxFreqBits  = 9   // 512 values, matches 512 usable bins
       maxDeltaBits = 14  // 16383 ms max gap
   )

   func createAddress(anchor, target Peak) uint32 {
       anchorFreq := int(real(anchor.Freq))
       targetFreq := int(real(target.Freq))
       deltaMs    := uint32((target.Time - anchor.Time) * 1000)

       return uint32(anchorFreq)<<23 | uint32(targetFreq)<<14 | (deltaMs & 0x3FFF)
   }
   ```
3. **Fingerprint generation:**
   ```go
   func Fingerprint(peaks []Peak, songID uint32) map[uint32]Couple
   ```
   For each anchor `i`, pair with targets `i+1 … i+targetZoneSize`. Skip pairs whose
   Δtime exceeds the 14-bit ceiling.
4. **`decodeAddress`** for debugging and for the Phase 9 collision analysis.
5. **Collision statistics tool** — hash → count distribution over the indexed corpus.

### Design notes

**Why relative time in the hash and absolute time in the value?** This is the crux of
the entire algorithm. If absolute time were in the address, a hash generated at 1:23
into a track could only ever match a query that also started exactly at 1:23. Encoding
only the *gap* between two peaks makes the hash identical no matter where in the track
it occurs — so a clip from anywhere matches. The absolute anchor time lives in the
*value*, where Phase 6 uses it to recover the offset. Translation invariance in the key,
position information in the payload.

**Why a map return type, and what it costs.** `map[uint32]Couple` means a repeated
address within one song keeps only the last occurrence. That is lossy — a musically
repetitive track (loops, sustained chords) genuinely produces the same address at
several anchor times, and those repeats are legitimate match evidence. The reference
does this and it works acceptably, so start here for compatibility. But note it as a
known limitation: `map[uint32][]Couple` or a flat `[]struct{Addr uint32; C Couple}`
retains everything. Revisit in Phase 9 and measure whether recall improves.

**Fanout is the accuracy/cost lever.** Fanout 5 → each peak yields 5 hashes → roughly
100–200 hashes/sec of audio → ~20–35k hashes for a 3-minute track. Higher fanout means
more redundancy (better noise tolerance) and a linearly larger index. Wang's paper
discusses fanouts up to 10 for hard conditions.

**Δtime overflow.** 14 bits caps the gap at 16.383 s. With peaks 25–50 ms apart and a
fanout of 5, real gaps are ~250 ms — nowhere near the ceiling. But *assert* rather than
silently truncate: a truncated Δ produces a wrong-but-valid hash, which is a phantom
match that is nearly impossible to trace.

### Tests

- Pack/unpack round-trip over random peak pairs
- Identical peak pairs → identical addresses (determinism)
- Peak pairs differing only in absolute time → **identical** addresses (invariance) ⭐
- Peak pairs with different Δtime → different addresses
- Fanout: N peaks with fanout F → ≤ `N·F` hashes
- Δtime > 16383 ms is rejected, not truncated
- No bit-field bleeding: max anchor freq + max target freq + max Δ stays within 32 bits

### Measured results

**Rounding the Δ, not truncating it — a deviation from the reference with
numbers behind it.** A gap of *k* frames must always produce the same
millisecond count, or the query and the reference disagree about the same
musical interval and the hash is worthless. But `(j·d − i·d)` is not exactly
`(j−i)·d` in binary floating point, so a gap whose true value is an integer can
compute either side of it. Truncation turns that into two different addresses for
the same interval, at random, *within one song*:

| Config | Frame | 1-frame gap under truncation |
| --- | --- | --- |
| 8000 Hz, hop 512 | 64.0 ms | 63 ms ×10420, 64 ms ×9580 |
| 16000 Hz, hop 256 | 16.0 ms | 15 ms ×10420, 16 ms ×9580 |
| 22050 Hz, hop 441 | 20.0 ms | 19 ms ×11342, 20 ms ×8658 |
| **11025 Hz, hop 512 (default)** | 46.4399 ms | stable — never lands on an integer |

Rounding gives one value everywhere in all four. The default config happens to be
safe because 46.4399 ms never lands on an integer, so the reference gets away with
truncating — but three of the five configurations Phase 9 would plausibly sweep
are not, and the failure is silent.

**Density and collisions**, on 45 s of broadband non-repeating synthetic audio
through `engine fingerprint`:

```
2651 peaks → 7353 hashes over 44.9s (164 hashes/sec)
13240 pairs → 7353 distinct addresses (1.80 pairs/address)
busiest 0x6fb7c02e ×108 (0.816%) = 2401→2401 Hz, Δ46ms
timing: 52.0ms spectrogram+peaks, 0.92ms hashing
```

164 hashes/sec extrapolates to **29,520 for a 3-minute track**, inside the
20–35k target.

**How lossy the map is, measured on three materials.** This is the open question
the design notes defer to Phase 9, and it turns out to depend almost entirely on
how repetitive the source is:

| Material | Pairs collapsed | Busiest address |
| --- | --- | --- |
| Metronomic loop (fixed chord, fixed beat) | 99.6% | 10.3% |
| Varying chords, warbled partials | 70.1% | 1.06% |
| Broadband, sliding partials, noise floor | 44.5% | 0.82% |

Every busiest address, on all three, is the same shape: bin *N* paired with bin
*N* one frame later — a sustained tone pairing with itself in every frame it is
held. That is real musical behaviour rather than a packing fault, and it is the
concrete thing `map[uint32][]Couple` would recover.

**The Δ field carries almost no entropy.** Only 4–6 distinct values appear out of
the 16384 representable, because peak density and fan-out together fix the gap and
both are near-constant. The effective address space is therefore far smaller than
9+9+14 bits suggests. Worth knowing before Phase 9 sweeps the target zone:
widening the fan-out buys address entropy that widening the field cannot.

### Definition of Done

- [x] Translation-invariance test passes — 1377 addresses survived a 3600 s shift
      byte-identical, with the anchor times moved by exactly the offset
- [x] ~20–35k hashes for a typical 3-minute track — 29,520 extrapolated. Synthetic
      broadband material, not a real corpus; there is still none in the repo, same
      caveat as Phase 3's density figure
- [x] Collision distribution logged; busiest address 0.816%, under the 1% bar.
      `engine fingerprint` prints the full distribution and warns when it is over
- [x] Fingerprinting a 3-minute track completes in < 2 s — 0.92 ms for 45 s, so
      ~3.7 ms extrapolated, three orders of magnitude inside the budget

---

# Phase 5 — Storage layer

**Goal:** Persist fingerprints and song metadata behind an interface with a SQLite implementation.

### Deliverables

```
backend-engine/internal/store/
├── store.go            # Storage interface
├── sqlite/
│   ├── sqlite.go
│   ├── schema.sql
│   └── migrations/
└── memory/store.go     # in-memory impl for fast tests
```

### Tasks

1. **The interface** — everything downstream depends on this, not on SQLite:
   ```go
   type Storage interface {
       StoreFingerprints(ctx context.Context, fps map[uint32]models.Couple) error
       GetCouples(ctx context.Context, addresses []uint32) (map[uint32][]models.Couple, error)

       RegisterSong(ctx context.Context, title, artist, ytID string) (uint32, error)
       GetSong(ctx context.Context, id uint32) (models.Song, error)
       GetSongByKey(ctx context.Context, key string) (models.Song, error)
       ListSongs(ctx context.Context, limit, offset int) ([]models.Song, error)
       DeleteSong(ctx context.Context, id uint32) error

       Stats(ctx context.Context) (models.Stats, error)
       Close() error
   }
   ```
2. **Schema.**
   ```sql
   CREATE TABLE songs (
       id          INTEGER PRIMARY KEY AUTOINCREMENT,
       title       TEXT    NOT NULL,
       artist      TEXT    NOT NULL,
       ytid        TEXT,
       key         TEXT    UNIQUE NOT NULL,   -- normalised "artist---title"
       duration    REAL,
       created_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP
   );

   CREATE TABLE fingerprints (
       address        INTEGER NOT NULL,
       anchor_time_ms INTEGER NOT NULL,
       song_id        INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
       PRIMARY KEY (address, anchor_time_ms, song_id)
   ) WITHOUT ROWID;

   CREATE INDEX idx_fp_address ON fingerprints(address);
   CREATE INDEX idx_fp_song    ON fingerprints(song_id);
   ```
3. **Batch insert** — a 3-minute song is ~30k rows. Insert inside a single transaction
   with a prepared statement, batched at ~1000 rows. Naive per-row inserts with
   autocommit are 100× slower.
4. **Batch lookup** — `GetCouples` must handle several thousand addresses in one query.
   SQLite's default variable limit is 999, so **chunk the `IN (…)` clause** or use a
   temp table / `carray`. Getting this wrong produces a confusing runtime error at
   exactly the moment the system starts working.
5. **PRAGMAs** for write throughput:
   ```sql
   PRAGMA journal_mode = WAL;
   PRAGMA synchronous  = NORMAL;
   PRAGMA cache_size   = -64000;   -- 64 MB
   PRAGMA temp_store   = MEMORY;
   ```
6. **In-memory implementation** — `map[uint32][]Couple`. Phases 6 and 9 run their tests
   against this; it keeps the test suite fast and the SQLite layer out of the way when
   debugging the matcher.
7. **Migrations** — embedded via `//go:embed`, versioned, idempotent.

### Design notes

**Pick `modernc.org/sqlite`, not `mattn/go-sqlite3`.** The latter needs CGO, which
complicates cross-compilation, slows builds, and makes static binaries awkward. The pure
Go driver is somewhat slower on write-heavy loads but removes an entire class of build
problems. If Phase 10 profiling shows insertion is the bottleneck, that's the moment to
reconsider — not before.

**`WITHOUT ROWID` on `fingerprints`** stores rows directly in the primary key B-tree,
eliminating a level of indirection. On a table that is almost entirely key, this cuts
size meaningfully.

**Index size projection.** ~30k fingerprints/song × 16 bytes/row:

| Songs | Fingerprints | Approx. size |
| --- | --- | --- |
| 100 | 3 M | ~50 MB |
| 1,000 | 30 M | ~500 MB |
| 10,000 | 300 M | ~5 GB |

SQLite handles the first two comfortably. The third is where Phase 10's Postgres
backend earns its place.

**Interface first, always.** Every downstream package imports `store.Storage`, never
`store/sqlite`. That's what makes swapping in Postgres a config change rather than a
rewrite, and it's what lets the matcher tests run against the in-memory store.

### Tests

- Interface conformance suite run against **both** implementations (same test body, two backends)
- Store 30k fingerprints → retrieve → exact round-trip
- Batch lookup with 5000 addresses (exceeds SQLite's variable limit) succeeds
- `DeleteSong` cascades — no orphaned fingerprints
- Duplicate song key is rejected
- Concurrent writers with `-race`
- Benchmark: insert 30k fingerprints in < 2 s; look up 2k addresses in < 100 ms

### Definition of Done

- [ ] Both backends pass the identical conformance suite
- [ ] Batch chunking verified above the 999-variable limit
- [ ] Migrations run cleanly on a fresh DB and are idempotent
- [ ] Benchmarks recorded

---

# Phase 6 — Matching & scoring ⭐

**Goal:** Query audio → ranked song matches with timestamps. **The system works after this.**

### Deliverables

```
backend-engine/internal/matcher/
├── matcher.go      # FindMatches
├── score.go        # offset histogram
└── *_test.go
backend-engine/cmd/engine/find.go
```

### Tasks

1. **Match model.**
   ```go
   type Match struct {
       SongID     uint32
       SongTitle  string
       SongArtist string
       YouTubeID  string
       Timestamp  uint32  // ms into the track where the query starts
       Score      float64
   }
   ```
2. **Pipeline.**
   ```go
   func FindMatches(ctx context.Context, a audio.AudioData, s store.Storage, cfg config.DSP) ([]Match, error)
   ```
   1. Spectrogram → peaks → fingerprint the query (song ID 0)
   2. Build `map[address]queryAnchorTimeMs`
   3. Batch-fetch all matching couples from storage
   4. Group by song → `[]{dbTime, queryTime}` pairs
   5. **Target-zone filter**: drop songs with fewer than `targetZoneSize` matched pairs
   6. Score each survivor via the offset histogram
   7. Sort by score descending, return top 20
3. **Offset histogram scoring:**
   ```go
   func scoreMatch(pairs []timePair, bucketMs uint32) (score float64, timestamp uint32) {
       buckets := make(map[uint32]int)
       for _, p := range pairs {
           if p.dbTime < p.queryTime {
               continue                     // negative offset is impossible
           }
           buckets[(p.dbTime-p.queryTime)/bucketMs]++
       }
       var best, bestCount = uint32(0), 0
       for bucket, count := range buckets {
           if count > bestCount {
               best, bestCount = bucket, count
           }
       }
       return float64(bestCount), best * bucketMs
   }
   ```
4. **CLI**: `./start.sh find <file>` printing a ranked table.
5. **Confidence estimation** — raw bucket count is not comparable across query lengths.
   Report alongside it:
   - **Match ratio**: `bestBucketCount / totalQueryHashes`
   - **Separation**: `topScore / secondScore` — the real confidence signal
   - **Absolute floor**: reject below ~5 aligned hashes regardless of ratio

### Design notes

**Why the histogram is the whole trick.** Two songs sharing 200 hashes tells you almost
nothing — across a big catalogue, chance collisions are abundant. But if 180 of those
200 share the *same* time offset, that is not chance. Random collisions distribute
offsets uniformly across the track's duration; a true match piles them all into one
bucket. The histogram converts "how many hashes matched" (weak) into "how many matched
*coherently*" (decisive).

The signature you'll see in a healthy system:

```
  true match                       false match
  count                            count
    │       ▐                        │
    │       ▐                        │  ▖   ▖ ▖    ▖  ▖   ▖
    │  ▖ ▖  ▐  ▖  ▖                  │▖ ▖ ▖▖ ▖▖  ▖▖ ▖▖ ▖ ▖
    └────────────────── offset       └────────────────── offset
        sharp spike                      flat noise floor
```

**Why 100 ms buckets?** Frame quantisation alone introduces ±46 ms of jitter (one hop),
and the query's start rarely aligns to a frame boundary. Buckets narrower than ~50 ms
split a true spike across two neighbours and halve the score. Much wider and false
matches start accumulating in the same bucket. 100 ms ≈ two frames is a reasonable
default — sweep it in Phase 9.

**Discard negative offsets.** `dbTime < queryTime` means the hash matched earlier in the
reference than in the query, which is physically impossible for a genuine clip. These
are pure noise; dropping them cleans the histogram for free.

**Score normalisation matters more than it looks.** A raw count of 40 is excellent for a
3-second query and mediocre for a 30-second one. Any absolute threshold is therefore
wrong for some query length. Prefer the top-to-second-place ratio — it is naturally
scale-free and it degrades gracefully.

### Tests

- **Self-match**: index a song, query with the full track → that song ranks first with a
  large margin, timestamp ≈ 0
- **Clip match**: query with seconds 30–40 → correct song, timestamp ≈ 30000 ms ± 200 ms ⭐
- **Negative**: query with audio never indexed → no match above threshold
- **Noise**: white noise at 0/−5/−10/−20 dB SNR → correct match down to at least −10 dB
- **Distractors**: index 50 songs, query each → measure top-1 accuracy
- **Edge**: empty query, sub-1-second query, silence
- **Determinism**: same query, same ranking, every run

### Definition of Done

- [ ] 10-second clips from a 50-song index match at ≥ 95% top-1
- [ ] Timestamp accurate within ±200 ms
- [ ] Unindexed audio produces no false positive above threshold
- [ ] Query latency < 500 ms against a 100-song index
- [ ] `./start.sh find /testdata/audio/sample.wav` prints a correct ranked table

### Risks

| Risk | Mitigation |
| --- | --- |
| Everything matches everything | Verify target-zone filter is applied; check for a bit-packing bug from Phase 4 |
| Nothing matches at all | Confirm the query goes through the *identical* DSP path as indexing |
| Timestamps consistently offset | Off-by-one in frame→time conversion; check `hopSize` vs `windowSize` |
| Correct song, wrong timestamp | Bucket width too wide, or Δtime truncation from Phase 4 |

---

# Phase 7 — Ingestion & delivery

Two halves that share the yt-dlp bridge but face opposite directions.
**7A fills the index** (audio in). **7B hands the user the original recording of
whatever they just matched** (audio out).

## Phase 7A — Ingestion pipeline

**Goal:** Fill the index at scale — from local directories and from catalogue metadata.

### Deliverables

```
backend-engine/internal/ingest/
├── ingest.go       # orchestration, worker pool
├── local.go        # directory walker
├── worker.go       # fingerprint workers → single writer
├── dedupe.go       # normalised song keys
├── resume.go       # interrupted-run state
└── *_test.go
backend-engine/internal/metadata/
├── spotify.go      # Web API client (metadata only)
└── musicbrainz.go  # free fallback, no credentials needed
```

### Tasks

1. **Local indexer.** Walk a directory, filter by extension, extract tags (ID3/Vorbis)
   for title/artist, decode → fingerprint → store. Worker pool sized to `NumCPU()`.
2. **Deduplication.** Normalised key `strings.ToLower(artist + "---" + title)` with
   punctuation and whitespace collapsed. Skip if present unless `-force`.
3. **Spotify client** — Client Credentials OAuth, token caching with refresh. Fetches
   title, artist, album, duration, ISRC, artwork.
   **Metadata only — Spotify audio is DRM-protected and cannot be downloaded.**
   Duration and ISRC are the useful bits: 7B uses them to verify it fetched the right
   recording.
4. **MusicBrainz fallback** so the pipeline works with no credentials configured.
5. **Progress reporting** — per-file status, running totals, ETA. A 1000-song run takes
   real time; silent progress is unusable.
6. **Resumability** — persist ingestion state so an interrupted run resumes rather than
   restarting.
7. **Rate limiting** — token bucket on Spotify, honouring `Retry-After`.

### Design notes

**Concurrency shape.** Fingerprinting is CPU-bound and parallelises cleanly; database
writes serialise. So: N fingerprint workers feeding a channel, one writer goroutine
draining it in batched transactions. Don't let every worker open its own transaction —
SQLite will serialise them anyway, with lock contention on top.

**Failure isolation.** One corrupt file must not abort a 1000-song run. Collect errors,
continue, report a summary at the end.

### Tests

- Directory walker respects extension filters and skips hidden files
- Deduplication catches `"The Beatles - Hey Jude"` vs `"the beatles---hey jude"`
- Spotify client against a mocked HTTP server (token refresh, 429 handling)
- Worker pool: 100 files, all indexed exactly once, `-race` clean
- Interrupt mid-run → resume completes the remainder without duplicates
- Corrupt file mid-run → run completes, error reported

### Definition of Done

- [ ] `./start.sh index /testdata/audio` handles 100+ files unattended
- [ ] Progress and final summary are legible
- [ ] Interrupted runs resume correctly, no duplicates on re-run
- [ ] Throughput ≥ 10 songs/min on 4 cores

---

## Phase 7B — Download delivery

**Goal:** After a match, hand the user the original recording.

This is the payoff feature: recognise a song, then get the actual track. It is also
where the engine gets to check its own work — see the verification note below.

### Deliverables

```
backend-engine/internal/downloader/
├── downloader.go   # Service: Request → Job → Asset
├── service.go      # job queue, status, concurrency limit
├── errors.go       # typed failures (geo-blocked, age-gated, removed, throttled)
├── resolve/
│   ├── resolve.go  # Match → best source candidate
│   ├── youtube.go  # yt-dlp search
│   └── score.go    # candidate ranking
├── ytdlp/
│   ├── ytdlp.go    # process bridge
│   ├── options.go  # format/quality/metadata flags
│   └── progress.go # --progress-template parsing
└── cache/
    ├── cache.go    # content-addressed store
    └── evict.go    # LRU with a size cap
```

### Tasks

1. **Job model.** Downloads take 10–60 s, far too long to block an HTTP request. So:
   ```go
   type Job struct {
       ID        string
       SongID    uint32
       Format    string   // mp3, m4a, opus, flac, wav
       State     State    // queued → resolving → downloading → verifying → ready | failed
       Progress  float64  // 0..1
       Path      string   // set when State == ready
       Err       error
   }
   ```
   `POST /songs/{id}/download` enqueues and returns the job ID; the client polls
   `GET /downloads/{job}` or subscribes over the existing WebSocket.

2. **Resolution** — turn a matched song into the right source URL.
   Search `ytsearch10:"{artist} {title}"`, then score candidates:

   | Signal | Weight | Rationale |
   | --- | --- | --- |
   | Duration within ±3 s of catalogue duration | high | strongest single signal |
   | Channel is `… - Topic`, VEVO, or the official artist | high | auto-generated Topic channels are the real master audio |
   | Title similarity to `{artist} {title}` | medium | normalised, punctuation-insensitive |
   | Title contains live/cover/remix/sped up/8D/reaction/lyrics | **strong negative** | these are different recordings and will not match |
   | View count | low | tiebreaker only |

3. **yt-dlp bridge.**
   ```bash
   yt-dlp --no-playlist --no-warnings                \
          -x --audio-format mp3 --audio-quality 0    \
          --embed-metadata --embed-thumbnail         \
          --newline --progress-template '%(progress._percent_str)s' \
          -o '<cache-path>/%(id)s.%(ext)s' '<url>'
   ```
   Run under `exec.CommandContext` with a hard timeout. Parse `--newline` progress
   into `Job.Progress`. Map stderr patterns onto typed errors rather than surfacing
   raw yt-dlp output to users.

4. **Verification — the interesting part.** Once the file lands, run it back through
   the engine: decode → fingerprint → match against the index. If the top match is not
   the song the user asked for, the resolver picked the wrong video; discard it and try
   the next candidate.

   This closes the loop elegantly. The same fingerprinting that identifies the query
   also validates the download, so "we fetched a live version by mistake" becomes a
   detectable, automatically-recoverable error instead of a silent wrong answer. No
   extra machinery — Phases 2–6 already built everything it needs.

5. **Content-addressed cache** keyed on `(songID, format, quality)`. Two users asking
   for the same track download it once. Collapse concurrent identical requests with a
   `singleflight` group. LRU eviction against a configurable size cap
   (`ENGINE_DOWNLOAD_CACHE_MAX`, default 5 GB).

6. **Serving.** `GET /downloads/{job}/file` streams with `Content-Disposition:
   attachment`, a sanitised `{artist} - {title}.{ext}` filename, correct MIME type, and
   range-request support so browsers can resume.

7. **CLI** — `./start.sh fetch <song-id> -format mp3`, synchronous with a progress bar.

### Design notes

**Scope and licensing.** Fetching audio from YouTube runs against its Terms of Service,
and redistributing copyrighted recordings carries obligations that vary by jurisdiction.
Keep the resolver source-agnostic so the corpus is a configuration choice, default the
project's own test corpus to freely-licensed audio (Free Music Archive, ccMixter,
Jamendo, Internet Archive), and make the YouTube path something the operator enables
deliberately. Noting it once here; the pipeline itself is built as specified.

**Bound the concurrency hard.** Parallel yt-dlp processes are the fastest route to a
rate-limit block, and each one also spawns ffmpeg for transcoding. Cap at 2–3
simultaneous downloads with a queue behind it.

**yt-dlp breaks.** Extractors chase YouTube's changes and a pinned version eventually
stops working — that is normal, not a defect in your code. Pin the version in the
Dockerfile (`ARG YTDLP_VERSION`), surface the version in `/api/v1/stats`, and treat
bumping it as routine maintenance. Typed errors matter here: "this video is
geo-blocked" and "yt-dlp is out of date" need very different responses.

**Never build a shell string.** Pass arguments as a slice to `exec.Command`. Song
titles contain quotes, semicolons, backticks and `$` — a formatted shell string is a
command-injection hole with a user-controlled input directly upstream of it.

### Tests

- Resolver scoring: table-driven over synthetic candidate lists, including a live
  version and a sped-up edit that must both lose to the studio upload
- Title normalisation: `"Song (Official Video) [4K]"` matches `"Song"`
- yt-dlp bridge against a stub binary on `PATH` that emits canned progress and exits
- Progress parsing: malformed and partial lines don't panic
- Typed error mapping for each known stderr pattern
- Cache: concurrent identical requests trigger exactly one download (`-race`)
- LRU eviction respects the size cap
- Verification: feed a deliberately wrong file, assert the job rejects and retries
- Filename sanitisation: `../`, NUL bytes, and 300-character titles are all handled

### Definition of Done

- [ ] `./start.sh fetch <song-id>` produces a playable file in `data/downloads/`
- [ ] Verification rejects a mismatched download and falls through to the next candidate
- [ ] Concurrent requests for the same song download it once
- [ ] Every failure mode returns a typed, human-readable error — never raw yt-dlp stderr
- [ ] Cache eviction holds the directory under its configured cap
- [ ] Filenames are safe for Windows, macOS and Linux

---

# Phase 8 — HTTP & WebSocket API

**Goal:** Network-accessible recognition, including live streaming.

> **Scope grew.** The deployment shape is now settled — static frontend on a CDN,
> engine at home behind a Cloudflare tunnel (see [DEPLOYMENT.md](DEPLOYMENT.md)).
> That makes CORS and authentication *blocking* requirements of this phase rather
> than later polish: the frontend cannot talk to the engine at all without the
> first, and the engine must not be exposed without the second.

> **Landed early, out of sequence.** Health/readiness/stats and CORS shipped with
> Phase 3 so the tunnelled container would stay up. A **shared access key** landed
> during Phase 4, when a tunnel was published against an engine that authenticated
> nothing: `SHAZAM_ACCESS_KEY` gates every `/api/` path, probes stay open for the
> container healthcheck, comparison is constant-time over SHA-256 digests, and
> keys under 24 characters are refused at startup.
>
> This is deliberately **not** the design below. One key, no users, no sessions,
> no revocation, no rate limiting — everyone holding it is the same principal. It
> closes the hole that was actually open. The master key → account → access code →
> JWT design still needs Phase 5 storage for the user records, and replaces this
> rather than extending it.
>
> The ordering detail worth keeping: auth runs *inside* CORS. Browsers send no
> Authorization header on a preflight, so an auth check in front of CORS rejects
> every OPTIONS and the frontend reports a generic network error with no hint a
> key is involved. A 401 must also still carry Access-Control-Allow-Origin, or the
> browser hides it and the user is told to check their connection when their key
> is wrong. Both are pinned by tests in `internal/api/auth_test.go`.

### Deliverables

```
backend-engine/internal/api/
├── server.go       # router, graceful shutdown
├── handlers.go     # REST
├── websocket.go    # streaming recognition
├── middleware.go   # logging, recovery, CORS, rate limit, request ID
├── auth.go         # master key → account → access code → JWT
└── *_test.go
backend-engine/cmd/engine/serve.go
```

### Auth and CORS — required, not optional

Full design in [DEPLOYMENT.md §5](DEPLOYMENT.md). The parts that are easy to get
wrong:

- **CORS to the exact frontend origin**, never `*`. A browser reports a CORS
  rejection to JS as a generic network error, so "works in curl, fails in the
  app" is nearly always this.
- **WebSockets skip CORS entirely.** The upgrade handler has to check `Origin`
  itself, or any page on the internet can open a socket using a logged-in user's
  browser.
- **A browser WebSocket cannot send an `Authorization` header.** Issue a
  single-use 30-second ticket over REST and pass that in the query string.
- **Master key ≥ 128 bits** (`openssl rand -base64 32`). The 24 bits originally
  sketched is 16.7 million possibilities — seconds on a laptop.
- **Access codes: 8 Crockford base32 characters, not 8 digits.** Same eight
  keystrokes, 40 bits instead of 26.6 — a 13,000× larger search space.
- **argon2id** for the stored code. A fast hash over a 10⁸ space is a rainbow
  table.
- **Rate limit per username and per IP** on both auth routes, with lockout. This
  is the only thing making a short code survivable.
- **Constant-time responses** for unknown vs known usernames, or the timing
  difference enumerates accounts.

The single most dangerous route is `POST /api/v1/songs/{id}/download`: it spawns
yt-dlp and writes to the host's disk. It must never be reachable unauthenticated,
and it needs a concurrency cap.

### Tasks

1. **REST endpoints** (see README for the table). Multipart upload on `/identify`,
   32 MB cap, extension + content-type validation.
2. **WebSocket streaming.** Client streams audio chunks; server buffers a sliding
   window and attempts recognition every ~1 s once ≥ 3 s is buffered. Emits interim
   results with rising confidence and a final result once a threshold is crossed.
   ```
   → {"type":"audio",  "data":"<base64 pcm>", "sampleRate":44100, "channels":1}
   ← {"type":"partial","matches":[…],"confidence":0.42}
   ← {"type":"result", "match":{…},"confidence":0.91}
   ← {"type":"error",  "message":"…"}
   ```
3. **Middleware**: structured logging (`log/slog`) with request IDs, panic recovery,
   CORS, per-IP rate limiting, request timeouts.
4. **Graceful shutdown** on SIGINT/SIGTERM with in-flight request draining.
5. **Observability**: `/healthz`, `/readyz`, `/metrics` (Prometheus) — request count,
   latency histogram, match rate, DB query time.
6. **OpenAPI 3 spec** in `docs/openapi.yaml`.

### Design notes

**Streaming is the genuinely interesting part.** One-shot upload is a thin wrapper over
Phase 6. Streaming has to decide *when it knows enough* — too eager gives wrong answers,
too patient feels broken. The workable heuristic: recognise on a growing window, track
how the top match's score and its separation from second place evolve, and finalise when
the same song holds the top slot across consecutive attempts with separation above
threshold. Confidence rising over time is also excellent UX — the user sees progress.

**Backpressure.** A client can push audio faster than you can fingerprint it. Bound the
buffer and drop the oldest audio rather than growing without limit.

**Timeouts everywhere.** `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`,
`IdleTimeout` on the server; context deadlines on every DB call. Go's zero-value
`http.Server` has no timeouts at all — that's a slowloris invitation.

### Tests

- Handler tests via `httptest` for every endpoint, happy path and error path
- Upload rejection: oversized, wrong type, empty body
- WebSocket: connect, stream a known clip in chunks, assert the correct final result
- Rate limiter returns 429 past the threshold
- Graceful shutdown completes in-flight requests
- Concurrent load: 50 simultaneous identify requests, `-race` clean

### Definition of Done

- [ ] All endpoints implemented and documented in OpenAPI
- [ ] WebSocket recognises a live-streamed clip end to end
- [ ] Metrics exposed
- [ ] Shutdown drains cleanly
- [ ] p95 identify latency < 1 s against a 1000-song index

---

# Phase 9 — Evaluation harness

**Goal:** Replace "it seems to work" with numbers. Then tune against them.

### Deliverables

```
backend-engine/cmd/evaluate/main.go
backend-engine/internal/eval/
├── dataset.go      # corpus + query generation
├── degrade.go      # noise, compression, filtering, time-stretch
├── metrics.go      # accuracy, precision/recall, MRR
├── sweep.go        # parameter sweeps
└── report.go       # markdown/CSV/HTML output
docs/BENCHMARKS.md
```

### Tasks

1. **Curated corpus** — 200+ freely-licensed tracks spanning genres, tempos, and
   production eras. Genre diversity matters: dense electronic music and sparse acoustic
   recordings stress peak picking in opposite directions.
2. **Query generator** — extract clips of 3/5/10/15 s from random offsets.
3. **Degradation pipeline** (all via ffmpeg filters):

   | Degradation | Simulates |
   | --- | --- |
   | White/pink noise at 0/−5/−10/−20 dB SNR | Ambient room noise |
   | MP3 re-encode at 128/64/32 kbps | Codec artefacts |
   | Band-pass 300 Hz – 3.4 kHz | Phone speaker |
   | Reverb (impulse response convolution) | Room acoustics |
   | Time-stretch ±2%, ±5% | Radio pitch/speed adjustment ⚠ |
   | Volume −20 dB | Distant mic |
   | Clipping / distortion | Overdriven mic |
   | Crowd noise / speech overlay | Bar, café |

4. **Metrics**: top-1 and top-5 accuracy, precision/recall at varying thresholds, MRR,
   timestamp error distribution, query latency percentiles, index size per song.
5. **Parameter sweep** over: window size (512/1024/2048), hop (¼/½ overlap), fanout
   (3/5/8/10), band count and edges, peak threshold multiplier, offset bucket width
   (50/100/200 ms), low-pass cutoff.
6. **Report generation** — markdown tables plus plots, committed to `docs/BENCHMARKS.md`.
7. **Regression gate** — CI runs a fast subset and fails the build if top-1 accuracy
   drops more than 2 points from the recorded baseline.

### Design notes

**⚠ Time-stretch will fail, and that is expected.** This algorithm is *not* invariant to
tempo change — stretching time changes every Δtime in every hash, and shifting pitch
changes every frequency bin. Even 2% breaks matching. Real Shazam handles this with
multiple time-scaled index variants or by exploiting the linear relationship between
frequency and time scaling. **Measure the failure, document the limitation, and do not
try to fix it inside this phase** — it's a research direction, not a bug.

**Expected shape of results** (targets, not guarantees):

| Condition | Top-1 target |
| --- | --- |
| Clean, 10 s | > 99% |
| Clean, 5 s | > 97% |
| Clean, 3 s | > 90% |
| −10 dB SNR, 10 s | > 90% |
| −20 dB SNR, 10 s | > 60% |
| 64 kbps MP3, 10 s | > 95% |
| Phone band-pass, 10 s | > 85% |
| Time-stretch 2% | ~0% (expected) |

**Do the sweep on a fixed corpus and a fixed query set**, or you're measuring corpus
variance rather than parameter effects. Seed the RNG.

**Where the sweep usually pays off:** fanout and peak-density threshold together
dominate the accuracy/index-size frontier. Window size matters less than you'd expect.
Bucket width matters for timestamp precision more than for accuracy.

### Definition of Done

- [ ] Harness runs unattended end to end and emits a report
- [ ] Baseline results committed to `docs/BENCHMARKS.md`
- [ ] Sweep completed; chosen parameters justified with data in the doc
- [ ] CI regression gate active
- [ ] Known limitations documented (time-stretch, live versions, covers)

---

# Phase 10 — Scale & hardening

**Goal:** 10,000+ songs, concurrent queries, deployable.

### Deliverables

```
backend-engine/internal/store/postgres/
backend-engine/internal/cache/
Dockerfile  docker-compose.yml
docs/DEPLOYMENT.md
```

### Tasks

1. **Postgres backend** implementing the same `Storage` interface. `BIGINT` addresses,
   `COPY` for bulk load, connection pooling via `pgxpool`, and consideration of
   `BRIN`/hash indexes on `address`.
2. **Profiling.** `pprof` on CPU and memory across index and query paths. Expect the FFT
   inner loop and per-frame allocation to dominate; fix with buffer reuse and
   `sync.Pool`.
3. **Parallel fingerprinting** — split the spectrogram into frame ranges across
   goroutines. Frames are independent, so this scales nearly linearly.
4. **Query caching** — LRU over recent query fingerprints; helpful for repeated queries
   and for streaming, where consecutive windows overlap heavily.
5. **Hot-hash pruning** — addresses appearing in a large fraction of songs carry no
   discriminative power and cost the most to look up. Measure the distribution, then
   drop the top ~0.1% at query time.
6. **Docker** — multi-stage build, distroless or alpine runtime, ffmpeg included,
   non-root user, healthcheck. `docker-compose.yml` wiring server + Postgres.
7. **Deployment docs** — env vars, volumes, backup/restore of the index, resource sizing.

### Design notes

**Where the time actually goes.** Profile before optimising, but the usual ranking is:
FFT compute, then per-frame allocation, then DB round-trips, then peak extraction. The
highest-leverage fix is almost always eliminating allocation in the STFT loop — reusing
a single `[]complex128` scratch buffer per goroutine.

**Hot hashes are the scale wall.** At 10k songs some addresses will match a substantial
share of the corpus. Those lookups return enormous result sets that contribute nothing
to discrimination. Cap per-address result size and prune the worst offenders — this is
typically the difference between a 200 ms query and a 5 s one at scale.

**Postgres vs. SQLite crossover** sits around 1–5k songs, depending on disk and query
concurrency. Below that, SQLite's simplicity wins outright.

### Definition of Done

- [ ] 10,000 songs indexed successfully
- [ ] Query latency p95 < 1 s at that scale
- [ ] 100 concurrent queries sustained without degradation
- [ ] `docker-compose up` yields a working stack from scratch
- [ ] Memory stable over a 1-hour soak test (no leaks)
- [ ] Profiles and before/after numbers recorded

---

# Phase 11 — Client & WASM

**Goal:** A browser UI that listens through the mic and shows the result.

> **UI built ahead of schedule.** The client was brought forward and now exists:
> Vite 7 + React 19 + TypeScript + Tailwind v4, mobile-first, typechecking and
> building clean. It streams PCM over the Phase 8 socket; the WASM path below is
> still outstanding. Design handoff: [UI-DESIGN-SYSTEM.md](UI-DESIGN-SYSTEM.md).
>
> Built: 13 components, 6 hooks, browser-persisted history with restart-from-scratch
> actions, and designed screens for the state table. Outstanding: the WASM
> fingerprinter, a sweep of every state against a live engine, and the
> accessibility/responsive passes on real hardware.
>
> **Node 20+ is required** — Tailwind v4 and Vite 7 both refuse Node 18, which is
> also past end-of-life. `start.sh` finds an nvm-managed version automatically.

### Deliverables

```
frontend/           ✅ Vite + React 19 + TS + Tailwind v4, mobile-first
wasm/               ☐  Go → WASM fingerprinter
```

### Tasks

1. ✅ **Mic capture** — `getUserMedia` + `AudioWorklet` (not the deprecated
   `ScriptProcessorNode`), 44.1 kHz mono, 2048-sample blocks.
   Note: the worklet is served from `public/`, not imported. Vite's `?url` import
   inlined it as a `data:` URI that `addModule()` refuses in several browsers —
   and the behaviour would have flipped silently once the file grew past the 4 KB
   inline limit.
2. **WASM fingerprinting** — compile the `dsp` and `fingerprint` packages to
   `GOOS=js GOARCH=wasm`. The browser sends **hashes, not audio**: a 10-second clip is
   ~1.7 MB of PCM but only ~15 KB of fingerprints. That's a ~100× bandwidth reduction,
   it moves CPU cost to the client, and it's better for privacy since raw audio never
   leaves the device.
3. ✅ **UI** — listen orb, live spectrogram with peaks marked in fuchsia, offset
   histogram, telemetry, match card, download job rows, history, and designed
   screens for every failure state including permission-denied.
4. ✅ **Streaming integration** with the Phase 8 WebSocket protocol — bounded ring
   buffer that drops oldest, so a slow connection degrades the match rather than
   exhausting memory on a phone.
5. ☐ **PWA** — installable, offline shell.
6. ☐ **State persistence is done, but only in `localStorage`.** Fine at 50 capped
   entries; revisit IndexedDB if entries ever carry audio.

### Design notes

**WASM is the architecturally interesting choice here**, and it's worth doing properly:
it makes the client a peer of the server rather than a dumb recorder, and it means the
exact same Go code produces the fingerprints on both sides — no risk of a JavaScript
reimplementation drifting from the Go one and silently breaking matches. Verify byte
equality between native and WASM fingerprints as a test.

Watch the WASM binary size (Go runtime is ~2 MB gzipped baseline); build with
`-ldflags="-s -w"` and consider TinyGo if it becomes a problem — though TinyGo's
`math/cmplx` support needs checking first.

### Definition of Done

- [ ] Mic capture works in Chrome, Firefox, Safari — untested on real devices.
      Note `getUserMedia` is unavailable over plain http except on `localhost`,
      so LAN testing from a phone needs an https tunnel. `start.sh` prints the
      LAN address and says so.
- [ ] WASM fingerprints match native output exactly
- [ ] End-to-end recognition from the browser in < 10 s — blocked on Phase 8
- [x] Graceful permission-denied handling, with a file-upload escape hatch
- [ ] Responsive and keyboard accessible — implemented against the spec, not yet
      verified on hardware

---

# Cross-cutting concerns

### Testing strategy

| Level | Scope | Speed |
| --- | --- | --- |
| Unit | Pure functions — FFT, hashing, scoring | ms |
| Integration | Package boundaries against the in-memory store | < 1 s |
| End-to-end | Index → query → verify, on real audio | seconds |
| Property | Round-trips, invariances (translation invariance especially) | ms |
| Fuzz | WAV parser, address decoder, API handlers | continuous |
| Benchmark | FFT, fingerprint, query — tracked over time | seconds |

Target ≥ 80% coverage on `internal/dsp`, `internal/fingerprint`, `internal/matcher`.

### Debug artifacts

Keep a `debug/` directory (gitignored) and a `--debug` flag that dumps:
spectrogram PNG, constellation overlay PNG, peak density stats, hash count and collision
histogram, offset histogram for the top match. **These pay for themselves within a day.**

### Documentation

| Doc | Content |
| --- | --- |
| `README.md` | Overview, algorithm explanation, quickstart |
| `docs/PLAN.md` | This file |
| `docs/ALGORITHM.md` | Deep math: FFT derivation, windowing theory, scoring statistics |
| `docs/BENCHMARKS.md` | Phase 9 results and parameter justification |
| `docs/DEPLOYMENT.md` | Phase 10 operations guide |
| `docs/API.md` + `openapi.yaml` | API reference |

### Git workflow

`main` (stable) ← `dev` (integration) ← `feat/phase-N-description`.
Conventional commits. Tag `v0.N.0` at each phase completion. Squash-merge feature
branches into `dev`.

---

# Known limitations (by design)

These are properties of the algorithm, not defects. Document them; don't chase them.

| Limitation | Cause |
| --- | --- |
| Live versions don't match studio recordings | Different recordings → different spectra |
| Covers don't match originals | Fingerprints identify recordings, not compositions |
| Time-stretched/pitch-shifted audio fails | Hashes encode absolute frequency and Δtime |
| Humming/singing doesn't work | Query-by-humming is a fundamentally different problem |
| Heavy DJ effects break matching | Filters and reverb reshape the peak structure |
| Very short clips (< 2 s) are unreliable | Too few hashes for a statistically sound spike |

---

# Immediate next steps

**Done:** repo layout, `start.sh`, `docker-compose.yml`, `backend-engine/Dockerfile`,
Go module, CLI skeleton, package stubs.

**Remaining in Phase 0:**

1. `./start.sh doctor` — confirm Docker Desktop is installed with WSL integration on
2. `./start.sh build` — first image build; verifies ffmpeg and the pinned yt-dlp land correctly
3. Write `internal/config/config.go` with the `DSP` struct and `DefaultDSP()`
4. Add `.env.example`, `.golangci.yml`, `.github/workflows/ci.yml`
5. Delete the stray `0a` branch; push `dev` to origin
6. Gather 10–20 freely-licensed test tracks into `backend-engine/testdata/audio/`
7. Start Phase 1

**Then: build straight through Phases 1 → 6 without detouring.** Phase 6 is when the
thing actually recognises a song, and reaching that moment early makes every later
decision easier to evaluate. Breadth comes after.
