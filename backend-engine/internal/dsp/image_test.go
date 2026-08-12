package dsp

import (
	"bytes"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// chirp sweeps linearly from startHz to endHz — the fixture that makes a
// spectrogram bug visible. A correct render shows one clean diagonal; aliasing
// adds a second line sloping the other way, and a framing error breaks the
// diagonal into steps.
func chirp(startHz, endHz, seconds, sampleRate float64) []float64 {
	n := int(seconds * sampleRate)
	out := make([]float64, n)
	// Integrate the instantaneous frequency to get phase; sweeping the argument
	// of Sin directly produces the wrong frequency everywhere except t=0.
	rate := (endHz - startHz) / seconds
	for i := range out {
		t := float64(i) / sampleRate
		phase := 2 * math.Pi * (startHz*t + 0.5*rate*t*t)
		out[i] = 0.8 * math.Sin(phase)
	}
	return out
}

func TestRenderSpectrogramDimensions(t *testing.T) {
	cfg := testDSP()
	signal := tone(1000, 1.0, float64(cfg.DecodeSampleRate()), 0.5)

	spec, err := Spectrogram(audioOf(signal, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}

	img, err := RenderSpectrogram(spec)
	if err != nil {
		t.Fatalf("RenderSpectrogram: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != len(spec) {
		t.Errorf("width %d, want %d frames", b.Dx(), len(spec))
	}
	if b.Dy() != len(spec[0]) {
		t.Errorf("height %d, want %d bins", b.Dy(), len(spec[0]))
	}
}

// TestRenderSpectrogramOrientation checks that low frequencies are at the bottom.
// Rendering a low tone and confirming the bright row is near the bottom edge is
// the only way to catch a flipped axis, which otherwise looks like a perfectly
// plausible image.
func TestRenderSpectrogramOrientation(t *testing.T) {
	cfg := testDSP()
	signal := tone(300, 1.0, float64(cfg.DecodeSampleRate()), 0.8)

	spec, err := Spectrogram(audioOf(signal, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}
	img, err := RenderSpectrogram(spec)
	if err != nil {
		t.Fatalf("RenderSpectrogram: %v", err)
	}

	height := img.Bounds().Dy()
	x := img.Bounds().Dx() / 2

	brightest, brightestY := -1, 0
	for y := 0; y < height; y++ {
		r, g, b, _ := img.At(x, y).RGBA()
		lum := int(r>>8) + int(g>>8) + int(b>>8)
		if lum > brightest {
			brightest, brightestY = lum, y
		}
	}

	// 300 Hz is bin ~28 of 513, so it should sit within the bottom ~10%.
	if brightestY < height*85/100 {
		t.Errorf("a 300 Hz tone rendered at y=%d of %d; low frequencies should be at the bottom",
			brightestY, height)
	}
}

// TestChirpProducesMonotonicDiagonal is the golden-image check from the plan,
// expressed as a property rather than a committed PNG: the brightest bin must
// climb steadily from the start of the recording to the end.
func TestChirpProducesMonotonicDiagonal(t *testing.T) {
	cfg := testDSP()
	fs := float64(cfg.DecodeSampleRate())
	signal := chirp(200, 4500, 4.0, fs)

	spec, err := Spectrogram(audioOf(signal, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}
	if len(spec) < 40 {
		t.Fatalf("got %d frames, need more for a meaningful sweep", len(spec))
	}

	// Sample the sweep at intervals rather than every frame: adjacent frames can
	// tie when the sweep is slower than one bin per hop.
	step := len(spec) / 20
	var previous int
	for i := 0; i < 20; i++ {
		f := i * step
		if f >= len(spec) {
			break
		}
		bin, _ := peakBin(spec[f])
		if i > 0 && bin <= previous {
			t.Errorf("sweep stalled or reversed: frame %d peaked at bin %d, previous %d",
				f, bin, previous)
		}
		previous = bin
	}

	first, _ := peakBin(spec[step])
	last, _ := peakBin(spec[len(spec)-1-step])
	t.Logf("chirp swept bin %d (%.0f Hz) to bin %d (%.0f Hz)",
		first, BinFreq(first, cfg), last, BinFreq(last, cfg))

	if BinFreq(first, cfg) > 600 {
		t.Errorf("sweep started at %.0f Hz, expected near 200", BinFreq(first, cfg))
	}
	if BinFreq(last, cfg) < 3500 {
		t.Errorf("sweep ended at %.0f Hz, expected near 4500", BinFreq(last, cfg))
	}
}

func TestWriteSpectrogramPNGDecodes(t *testing.T) {
	cfg := testDSP()
	signal := chirp(200, 4000, 2.0, float64(cfg.DecodeSampleRate()))

	spec, err := Spectrogram(audioOf(signal, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}

	var buf bytes.Buffer
	if err := WriteSpectrogramPNG(&buf, spec); err != nil {
		t.Fatalf("WriteSpectrogramPNG: %v", err)
	}

	img, err := png.Decode(&buf)
	if err != nil {
		t.Fatalf("the encoded PNG does not decode: %v", err)
	}
	if img.Bounds().Dx() != len(spec) {
		t.Errorf("decoded width %d, want %d", img.Bounds().Dx(), len(spec))
	}
}

func TestSaveSpectrogramPNGCreatesDirectories(t *testing.T) {
	cfg := testDSP()
	signal := tone(1000, 0.5, float64(cfg.DecodeSampleRate()), 0.5)

	spec, err := Spectrogram(audioOf(signal, cfg), cfg)
	if err != nil {
		t.Fatalf("Spectrogram: %v", err)
	}

	path := filepath.Join(t.TempDir(), "nested", "deeper", "spectrogram.png")
	if err := SaveSpectrogramPNG(path, spec); err != nil {
		t.Fatalf("SaveSpectrogramPNG: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() == 0 {
		t.Error("wrote an empty file")
	}
}

func TestRenderRejectsEmpty(t *testing.T) {
	if _, err := RenderSpectrogram(nil); err == nil {
		t.Error("RenderSpectrogram(nil): want an error")
	}
	if _, err := RenderSpectrogram([][]float64{{}}); err == nil {
		t.Error("RenderSpectrogram(no bins): want an error")
	}
}

// TestRenderSilence guards the divide-by-peak: an all-zero spectrogram must
// render rather than produce NaN coordinates or panic.
func TestRenderSilence(t *testing.T) {
	spec := make([][]float64, 10)
	for i := range spec {
		spec[i] = make([]float64, 20)
	}
	img, err := RenderSpectrogram(spec)
	if err != nil {
		t.Fatalf("RenderSpectrogram: %v", err)
	}
	if img.Bounds().Dx() != 10 || img.Bounds().Dy() != 20 {
		t.Errorf("bounds %v, want 10x20", img.Bounds())
	}
}

func TestViridisIsMonotonicInLuminance(t *testing.T) {
	// The property that makes the map readable: brighter must mean louder,
	// everywhere. A map that dips invents contours the data does not have.
	previous := -1
	for i := 0; i <= 100; i++ {
		c := viridis(float64(i) / 100)
		// Rec. 601 luma, scaled to integers to tolerate the 8-bit quantisation
		// that makes a strict float comparison flap.
		lum := (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000
		if lum < previous-1 {
			t.Errorf("luminance dipped at t=%.2f: %d after %d", float64(i)/100, lum, previous)
		}
		previous = lum
	}
}

func TestViridisClampsOutOfRange(t *testing.T) {
	lo := viridis(-1)
	if lo != viridis(0) {
		t.Error("viridis(-1) should clamp to viridis(0)")
	}
	hi := viridis(2)
	if hi != viridis(1) {
		t.Error("viridis(2) should clamp to viridis(1)")
	}
	if hi.A != 255 {
		t.Errorf("alpha = %d, want 255", hi.A)
	}
}

// TestDebugArtefact writes a real PNG when SHAZAM_DEBUG_ARTEFACTS is set, so
// there is a one-command way to produce something to actually look at. Skipped by
// default: CI has no use for the file, and the plan is explicit that a human
// looking at this image is the point.
func TestDebugArtefact(t *testing.T) {
	if os.Getenv("SHAZAM_DEBUG_ARTEFACTS") == "" {
		t.Skip("set SHAZAM_DEBUG_ARTEFACTS=1 to write debug/*.png")
	}

	cfg := testDSP()
	fs := float64(cfg.DecodeSampleRate())

	fixtures := map[string][]float64{
		"chirp.png": chirp(100, 5000, 5, fs),
		"tone.png":  tone(1000, 2, fs, 0.8),
		"alias.png": tone(8000, 2, fs, 0.8),
	}

	for name, signal := range fixtures {
		spec, err := Spectrogram(audioOf(signal, cfg), cfg)
		if err != nil {
			t.Fatalf("Spectrogram(%s): %v", name, err)
		}
		path := DebugPath(name)
		if err := SaveSpectrogramPNG(path, spec); err != nil {
			t.Fatalf("SaveSpectrogramPNG(%s): %v", name, err)
		}
		t.Logf("wrote %s — %s", path, SpectrogramSummary(spec, cfg))
	}
}
