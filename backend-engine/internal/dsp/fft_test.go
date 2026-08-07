package dsp

import (
	"math"
	"math/cmplx"
	"math/rand"
	"sync"
	"testing"
)

// naiveDFT is the O(n²) definition, used as the oracle. It is transcribed
// directly from the formula so that a mistake in the fast path cannot hide
// behind the same mistake in the reference.
func naiveDFT(x []complex128) []complex128 {
	n := len(x)
	out := make([]complex128, n)
	for k := 0; k < n; k++ {
		var sum complex128
		for t := 0; t < n; t++ {
			angle := -2 * math.Pi * float64(k) * float64(t) / float64(n)
			sum += x[t] * cmplx.Exp(complex(0, angle))
		}
		out[k] = sum
	}
	return out
}

func randomSignal(n int, seed int64) []complex128 {
	r := rand.New(rand.NewSource(seed))
	x := make([]complex128, n)
	for i := range x {
		x[i] = complex(r.Float64()*2-1, r.Float64()*2-1)
	}
	return x
}

func TestFFTMatchesNaiveDFT(t *testing.T) {
	for _, n := range []int{1, 2, 4, 8, 16, 64, 256, 1024} {
		t.Run(sizeName(n), func(t *testing.T) {
			x := randomSignal(n, int64(n))
			want := naiveDFT(x)

			got, err := FFT(x)
			if err != nil {
				t.Fatalf("FFT: %v", err)
			}
			for k := range want {
				if d := cmplx.Abs(got[k] - want[k]); d > 1e-9 {
					t.Fatalf("bin %d: got %v, want %v (differs by %g)", k, got[k], want[k], d)
				}
			}
		})
	}
}

// TestFFTParseval catches normalisation errors, which are the failure mode a
// spot-check of a few bins sails straight past: scale every output by a constant
// and the peak is still in the right place.
func TestFFTParseval(t *testing.T) {
	const n = 512
	x := randomSignal(n, 7)

	var timeEnergy float64
	for _, v := range x {
		timeEnergy += real(v)*real(v) + imag(v)*imag(v)
	}

	X, err := FFT(x)
	if err != nil {
		t.Fatalf("FFT: %v", err)
	}
	var freqEnergy float64
	for _, v := range X {
		freqEnergy += real(v)*real(v) + imag(v)*imag(v)
	}
	freqEnergy /= float64(n)

	if rel := math.Abs(timeEnergy-freqEnergy) / timeEnergy; rel > 1e-12 {
		t.Errorf("Parseval violated: time %g, freq %g, relative error %g",
			timeEnergy, freqEnergy, rel)
	}
}

// TestFFTImpulseIsFlat is the cheapest possible check that the twiddle table is
// indexed correctly: a unit impulse must excite every bin equally.
func TestFFTImpulseIsFlat(t *testing.T) {
	const n = 256
	x := make([]complex128, n)
	x[0] = 1

	X, err := FFT(x)
	if err != nil {
		t.Fatalf("FFT: %v", err)
	}
	for k, v := range X {
		if cmplx.Abs(v-1) > 1e-12 {
			t.Fatalf("bin %d = %v, want 1", k, v)
		}
	}
}

// TestFFTShiftedImpulse checks phase, which a flat-magnitude test cannot: an
// impulse at sample 1 must produce a unit-magnitude spectrum whose phase advances
// linearly.
func TestFFTShiftedImpulse(t *testing.T) {
	const n = 64
	x := make([]complex128, n)
	x[1] = 1

	X, err := FFT(x)
	if err != nil {
		t.Fatalf("FFT: %v", err)
	}
	for k, v := range X {
		want := cmplx.Exp(complex(0, -2*math.Pi*float64(k)/float64(n)))
		if cmplx.Abs(v-want) > 1e-12 {
			t.Fatalf("bin %d = %v, want %v", k, v, want)
		}
	}
}

func TestFFTRoundTrip(t *testing.T) {
	const n = 1024
	x := randomSignal(n, 11)

	X, err := FFT(x)
	if err != nil {
		t.Fatalf("FFT: %v", err)
	}
	back, err := IFFT(X)
	if err != nil {
		t.Fatalf("IFFT: %v", err)
	}
	for i := range x {
		if cmplx.Abs(back[i]-x[i]) > 1e-12 {
			t.Fatalf("sample %d: got %v, want %v", i, back[i], x[i])
		}
	}
}

// TestFFTKnownTone is the verification identity from the plan: a pure sine at f
// peaks at bin round(f*N/fs).
func TestFFTKnownTone(t *testing.T) {
	const (
		n    = 1024
		fs   = 11025.0
		freq = 1000.0
	)
	x := make([]complex128, n)
	for i := range x {
		x[i] = complex(math.Sin(2*math.Pi*freq*float64(i)/fs), 0)
	}

	X, err := FFT(x)
	if err != nil {
		t.Fatalf("FFT: %v", err)
	}

	peak, peakBin := 0.0, -1
	for k := 0; k <= n/2; k++ {
		if m := cmplx.Abs(X[k]); m > peak {
			peak, peakBin = m, k
		}
	}

	want := int(math.Round(freq * n / fs)) // 93
	if want != 93 {
		t.Fatalf("test premise is wrong: expected bin 93, computed %d", want)
	}
	if peakBin < want-1 || peakBin > want+1 {
		t.Errorf("peak at bin %d, want %d ± 1", peakBin, want)
	}
}

func TestFFTRejectsNonPowerOfTwo(t *testing.T) {
	for _, n := range []int{0, 3, 5, 100, 1000} {
		if _, err := FFT(make([]complex128, n)); err == nil {
			t.Errorf("FFT(len %d): want an error", n)
		}
	}
}

// TestPlanConcurrentUse is what lets Phase 10 parallelise across frames. Run
// under -race this fails loudly if a Plan ever acquires mutable state.
func TestPlanConcurrentUse(t *testing.T) {
	const (
		n       = 256
		workers = 8
	)
	plan, err := PlanFor(n)
	if err != nil {
		t.Fatalf("PlanFor: %v", err)
	}

	want := naiveDFT(randomSignal(n, 3))

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := randomSignal(n, 3) // each goroutine owns its buffer
			plan.Forward(buf)
			for k := range want {
				if cmplx.Abs(buf[k]-want[k]) > 1e-9 {
					t.Errorf("bin %d diverged under concurrency", k)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestPlanForCachesBySize(t *testing.T) {
	a, err := PlanFor(512)
	if err != nil {
		t.Fatalf("PlanFor: %v", err)
	}
	b, err := PlanFor(512)
	if err != nil {
		t.Fatalf("PlanFor: %v", err)
	}
	if a != b {
		t.Error("PlanFor returned distinct plans for the same size")
	}
	if a.Size() != 512 {
		t.Errorf("Size = %d, want 512", a.Size())
	}
}

func TestPlanSizeMismatchPanics(t *testing.T) {
	plan, err := PlanFor(64)
	if err != nil {
		t.Fatalf("PlanFor: %v", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("want a panic when the buffer length disagrees with the plan")
		}
	}()
	plan.Forward(make([]complex128, 32))
}

func TestMagnitudes(t *testing.T) {
	in := []complex128{complex(3, 4), complex(0, 0), complex(-5, 12)}
	dst := make([]float64, len(in))
	Magnitudes(dst, in)

	for i, want := range []float64{5, 0, 13} {
		if math.Abs(dst[i]-want) > 1e-12 {
			t.Errorf("magnitude %d = %v, want %v", i, dst[i], want)
		}
	}
}

func sizeName(n int) string {
	switch n {
	case 1:
		return "n1"
	case 2:
		return "n2"
	case 4:
		return "n4"
	case 8:
		return "n8"
	case 16:
		return "n16"
	case 64:
		return "n64"
	case 256:
		return "n256"
	default:
		return "n1024"
	}
}

func BenchmarkFFT1024(b *testing.B) {
	plan, err := PlanFor(1024)
	if err != nil {
		b.Fatalf("PlanFor: %v", err)
	}
	buf := randomSignal(1024, 1)
	work := make([]complex128, 1024)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(work, buf)
		plan.Forward(work)
	}
}
