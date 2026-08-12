// Package dsp provides the signal-processing primitives: FFT, windowing,
// filtering, decimation and the short-time Fourier transform that turns a
// recording into the spectrogram everything downstream is built from.
package dsp

import (
	"fmt"
	"math"
	"math/bits"
	"sync"
)

// Plan holds everything a transform of a given size needs precomputed: the
// twiddle factors and the bit-reversal permutation.
//
// Building one costs O(n log n); running a transform without one costs an
// evaluation of cmplx.Exp inside the innermost butterfly loop, which dominates
// the profile completely. A three-minute track is roughly 4300 transforms, so
// this is the difference between a fingerprint taking a second and taking a
// minute.
//
// A Plan is read-only once built and is safe for concurrent use, which is what
// lets Phase 10 parallelise across frames without a plan per goroutine.
type Plan struct {
	n   int
	rev []int
	// tw[k] = exp(-2*pi*i*k/n) for k in [0, n/2).
	tw []complex128
}

var planCache sync.Map // int -> *Plan

// NewPlan builds a transform plan for size n, which must be a power of two.
func NewPlan(n int) (*Plan, error) {
	if n <= 0 || bits.OnesCount(uint(n)) != 1 {
		return nil, fmt.Errorf("dsp: FFT size must be a positive power of two, got %d", n)
	}

	p := &Plan{n: n, rev: make([]int, n), tw: make([]complex128, n/2)}

	// Bit-reversal permutation, built incrementally: rev[i] is rev[i>>1] shifted
	// down one place, with i's low bit moved to the top.
	shift := bits.TrailingZeros(uint(n))
	for i := 1; i < n; i++ {
		p.rev[i] = p.rev[i>>1]>>1 | (i&1)<<(shift-1)
	}

	for k := range p.tw {
		angle := -2 * math.Pi * float64(k) / float64(n)
		p.tw[k] = complex(math.Cos(angle), math.Sin(angle))
	}
	return p, nil
}

// PlanFor returns a cached plan for size n, building one on first use.
func PlanFor(n int) (*Plan, error) {
	if cached, ok := planCache.Load(n); ok {
		return cached.(*Plan), nil
	}
	p, err := NewPlan(n)
	if err != nil {
		return nil, err
	}
	// A concurrent builder may have won the race; either plan is equivalent.
	actual, _ := planCache.LoadOrStore(n, p)
	return actual.(*Plan), nil
}

// Size reports the transform length this plan handles.
func (p *Plan) Size() int { return p.n }

// Forward computes the DFT of a in place. len(a) must equal p.Size().
//
// Iterative radix-2 Cooley–Tukey: permute into bit-reversed order, then combine
// pairs into progressively longer transforms. The recursive formulation is
// easier to read but allocates a pair of slices per level per call.
func (p *Plan) Forward(a []complex128) {
	p.transform(a)
}

// Inverse computes the inverse DFT of a in place, scaled by 1/n.
//
// Implemented by conjugating around a forward transform rather than as a second
// butterfly loop: it is the same arithmetic, and one loop that is definitely
// correct beats two that are nearly identical.
func (p *Plan) Inverse(a []complex128) {
	for i := range a {
		a[i] = complex(real(a[i]), -imag(a[i]))
	}
	p.transform(a)
	scale := 1 / float64(p.n)
	for i := range a {
		a[i] = complex(real(a[i])*scale, -imag(a[i])*scale)
	}
}

func (p *Plan) transform(a []complex128) {
	if len(a) != p.n {
		panic(fmt.Sprintf("dsp: plan is size %d, got %d samples", p.n, len(a)))
	}

	for i, j := range p.rev {
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}

	for length := 2; length <= p.n; length <<= 1 {
		half := length / 2
		// Stride into the twiddle table: at this level only every (n/length)-th
		// factor is used.
		step := p.n / length
		for start := 0; start < p.n; start += length {
			for k := 0; k < half; k++ {
				u := a[start+k]
				v := a[start+k+half] * p.tw[k*step]
				a[start+k] = u + v
				a[start+k+half] = u - v
			}
		}
	}
}

// FFT returns the DFT of x. len(x) must be a power of two.
//
// Allocating convenience wrapper — the STFT path uses a Plan and its own scratch
// buffers instead.
func FFT(x []complex128) ([]complex128, error) {
	p, err := PlanFor(len(x))
	if err != nil {
		return nil, err
	}
	out := make([]complex128, len(x))
	copy(out, x)
	p.Forward(out)
	return out, nil
}

// IFFT returns the inverse DFT of x, scaled by 1/len(x).
func IFFT(x []complex128) ([]complex128, error) {
	p, err := PlanFor(len(x))
	if err != nil {
		return nil, err
	}
	out := make([]complex128, len(x))
	copy(out, x)
	p.Inverse(out)
	return out, nil
}

// Magnitudes fills dst with |a[k]| for the first len(dst) bins.
//
// math.Hypot rather than sqrt(re²+im²): the naive form overflows for large
// values and loses precision for small ones, and this runs on every bin of every
// frame.
func Magnitudes(dst []float64, a []complex128) {
	for i := range dst {
		dst[i] = math.Hypot(real(a[i]), imag(a[i]))
	}
}
