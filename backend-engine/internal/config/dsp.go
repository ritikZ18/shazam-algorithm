package config

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/bits"
)

// DSP holds the signal-processing parameters that define a fingerprint.
//
// These are struct fields rather than package constants on purpose. Phase 9 sweeps
// them to measure their effect on accuracy, and constants would make that a refactor
// across every DSP call site instead of a config change.
//
// Defaults follow the seek-tune reference implementation.
type DSP struct {
	SampleRate   int     // working rate after decimation, Hz
	DSPRatio     int     // decimation factor from the decode rate down to SampleRate
	WindowSize   int     // STFT window length, samples
	HopSize      int     // STFT hop length, samples
	MaxFreq      float64 // low-pass cutoff and highest indexed frequency, Hz
	TargetZone   int     // peaks paired with each anchor (fan-out)
	OffsetBucket int     // time-offset histogram bucket width, ms
}

// DefaultDSP returns the reference parameter set: 44.1 kHz decoded audio decimated
// 4:1 to 11.025 kHz, analysed with a 1024-sample window and 50% overlap.
func DefaultDSP() DSP {
	return DSP{
		SampleRate:   11025,
		DSPRatio:     4,
		WindowSize:   1024,
		HopSize:      512,
		MaxFreq:      5000,
		TargetZone:   5,
		OffsetBucket: 100,
	}
}

// DecodeSampleRate is the rate audio must be decoded at for the decimation chain to
// land on SampleRate. With the defaults this is the familiar 44100.
func (d DSP) DecodeSampleRate() int { return d.SampleRate * d.DSPRatio }

// BinWidth is the frequency span of one FFT bin, in Hz.
func (d DSP) BinWidth() float64 { return float64(d.SampleRate) / float64(d.WindowSize) }

// Bins is the number of usable bins in a real-input FFT of WindowSize samples:
// everything above Nyquist mirrors the lower half and carries no new information.
func (d DSP) Bins() int { return d.WindowSize/2 + 1 }

// MaxBin is the highest bin index that still falls at or below MaxFreq.
func (d DSP) MaxBin() int {
	b := int(d.MaxFreq / d.BinWidth())
	if b >= d.Bins() {
		b = d.Bins() - 1
	}
	return b
}

// FrameDuration is the time advance between consecutive STFT frames, in seconds.
// This is the resolution of every timestamp the fingerprinter produces.
func (d DSP) FrameDuration() float64 { return float64(d.HopSize) / float64(d.SampleRate) }

// Signature is a short stable digest of the parameters. Fingerprints are only
// comparable to queries produced with identical settings, so the index records this
// and refuses to serve a query whose signature differs.
func (d DSP) Signature() string {
	h := sha256.New()
	for _, v := range []uint64{
		uint64(d.SampleRate), uint64(d.DSPRatio), uint64(d.WindowSize),
		uint64(d.HopSize), uint64(d.MaxFreq * 1000), uint64(d.TargetZone),
		uint64(d.OffsetBucket),
	} {
		_ = binary.Write(h, binary.LittleEndian, v)
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:8])
}

// Validate reports the first parameter that would break the pipeline downstream.
func (d DSP) Validate() error {
	switch {
	case d.SampleRate <= 0:
		return fmt.Errorf("dsp: sample rate must be positive, got %d", d.SampleRate)
	case d.DSPRatio < 1:
		return fmt.Errorf("dsp: ratio must be at least 1, got %d", d.DSPRatio)
	case d.WindowSize <= 0 || bits.OnesCount(uint(d.WindowSize)) != 1:
		// The radix-2 FFT in Phase 2 requires a power of two.
		return fmt.Errorf("dsp: window size must be a power of two, got %d", d.WindowSize)
	case d.HopSize <= 0 || d.HopSize > d.WindowSize:
		return fmt.Errorf("dsp: hop size must be in (0, %d], got %d", d.WindowSize, d.HopSize)
	case d.MaxFreq <= 0:
		return fmt.Errorf("dsp: max frequency must be positive, got %v", d.MaxFreq)
	case d.MaxFreq > float64(d.SampleRate)/2:
		// Above Nyquist there is nothing to index; asking for it means the rate or
		// the cutoff is wrong, and silently clamping would hide that.
		return fmt.Errorf("dsp: max frequency %v exceeds Nyquist %v", d.MaxFreq, float64(d.SampleRate)/2)
	case d.TargetZone < 1:
		return fmt.Errorf("dsp: target zone must be at least 1, got %d", d.TargetZone)
	case d.OffsetBucket < 1:
		return fmt.Errorf("dsp: offset bucket must be at least 1 ms, got %d", d.OffsetBucket)
	}
	return nil
}
