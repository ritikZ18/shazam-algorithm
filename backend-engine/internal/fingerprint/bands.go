// Package fingerprint turns a spectrogram into a constellation map and then into
// hashes.
//
// The constellation map is the sparse (time, frequency) set of spectral peaks
// that survives compression, EQ and background noise. Everything after this point
// works on peaks rather than audio.
package fingerprint

import (
	"fmt"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// Band is a half-open range of FFT bin indices, [Lo, Hi).
type Band struct {
	Lo, Hi int
}

// Width is the number of bins the band covers.
func (b Band) Width() int { return b.Hi - b.Lo }

// referenceBands are the six logarithmic bands from the reference
// implementation, defined against a 1024-point window.
//
// Logarithmic because pitch perception is logarithmic and so is musical
// structure — an octave is a doubling. Six equal linear slices would be 918 Hz
// each, cramming bass, kick drums and most vocal fundamentals into the first one
// while spending five bands above 900 Hz where there is comparatively little
// distinctive content. Log bands put resolution where the information is.
//
// At the default 10.77 Hz/bin these are roughly:
//
//	0–108 Hz     bass, kick fundamentals
//	108–215 Hz   low end, bass notes
//	215–431 Hz   lower midrange
//	431–861 Hz   midrange, vocal fundamentals
//	861–1723 Hz  upper midrange, presence
//	1723–5512 Hz brightness, percussion transients
var referenceBands = []Band{
	{0, 10}, {10, 20}, {20, 40}, {40, 80}, {80, 160}, {160, 512},
}

// referenceWindowSize is the window the bands above were defined against.
const referenceWindowSize = 1024

// DefaultBands returns the reference bands unscaled.
func DefaultBands() []Band {
	out := make([]Band, len(referenceBands))
	copy(out, referenceBands)
	return out
}

// BandsFor returns the bands scaled to the configured window size and clamped to
// the bins that actually exist.
//
// The scaling matters for Phase 9: sweeping WindowSize across 512/1024/2048 with
// edges hard-coded to a 1024-point window would either index out of range or
// silently ignore half the spectrum. Proportional scaling keeps each band
// covering the same frequency range whatever the resolution.
func BandsFor(cfg config.DSP) ([]Band, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	bins := cfg.Bins()
	scale := float64(cfg.WindowSize) / referenceWindowSize

	out := make([]Band, 0, len(referenceBands))
	previous := 0
	for _, b := range referenceBands {
		lo := previous
		hi := int(float64(b.Hi) * scale)
		if hi > bins {
			hi = bins
		}
		// A band that scaled down to nothing is dropped rather than kept as an
		// empty range: an empty band contributes a zero to the threshold mean and
		// drags it down, which quietly changes how many peaks survive.
		if hi <= lo {
			continue
		}
		out = append(out, Band{Lo: lo, Hi: hi})
		previous = hi
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("fingerprint: window size %d is too small for any band", cfg.WindowSize)
	}
	return out, nil
}
