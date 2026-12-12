# Algorithm

SignalIndex implements landmark-based acoustic fingerprinting: retain repeatable
time-frequency events instead of comparing raw samples.

## Canonical audio

Inputs become mono floating-point PCM. A low-pass filter precedes decimation so
content above the new Nyquist limit does not alias into the recognition band.
The default working rate is 11,025 Hz.

## STFT

Defaults use 1,024-sample frames, a 512-sample hop, and a Hann window:

```math
X(m,k) = \sum_{n=0}^{N-1} x[n+mH]w[n]e^{-j2\pi kn/N}
```

The engine uses a reusable, iterative radix-2 Cooley–Tukey FFT plan.

## Constellation map

The magnitude spectrogram is divided into logarithmic frequency bands. Strong
local maxima survive as sparse `(time, frequency-bin, magnitude)` peaks. Local
dominance is more stable than absolute amplitude through speakers, rooms,
codecs, and microphones.

## Landmark pairing

Each peak anchors a configurable number of following targets:

```text
hash = (anchorFrequency, targetFrequency, targetTime - anchorTime)
```

```text
31                23                14                       0
┌─────────────────┬─────────────────┬────────────────────────┐
│ anchor freq  9b │ target freq  9b │   delta time      14b │
└─────────────────┴─────────────────┴────────────────────────┘
```

Excluding absolute time makes the address translation-invariant. Absolute anchor
time is stored with the song ID in the inverted-index posting.

## Temporal alignment

For each retrieved posting:

```text
offset = databaseAnchorTime - queryAnchorTime
```

Offsets are quantized into 100 ms buckets. Accidental collisions disperse;
genuine matches agree on a dominant translation. The timestamp is the mean of
the real offsets in the winning bucket, avoiding lower-bound bucket bias.

## Confidence

Confidence is not raw hash count. Ranking considers aligned evidence, match
ratio, and separation from the runner-up. Callers choose thresholds according
to the cost of a false identification.

## Trade-offs

| Parameter | Helps | Cost |
| --- | --- | --- |
| FFT size | Frequency resolution | Temporal precision and compute |
| Peak density | Recall under degradation | Index size and noisy postings |
| Fan-out | Pair survival probability | Hash count and lookup work |
| Bucket width | Timing-jitter tolerance | Candidate discrimination |
| Confidence floor | Precision | Recall |

Defaults are starting points and require measurement on a fixed corpus.

## Known limitations

- Identifies a recording, not a melody or composition.
- Tempo/pitch changes alter pair deltas or frequencies.
- `map[uint32]Couple` collapses repeated addresses within one recording.
- FFT sizes exceeding the 9-bit frequency fields are rejected.
- Synthetic tests do not substitute for a real-world corpus.
