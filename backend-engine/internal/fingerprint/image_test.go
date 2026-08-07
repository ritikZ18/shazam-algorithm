package fingerprint

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestRenderConstellationDimensions(t *testing.T) {
	cfg := testDSP()
	signal := musicLike(3, float64(cfg.DecodeSampleRate()))
	spec := spectrogramOf(t, signal, cfg)

	peaks, err := ExtractPeaks(spec, cfg)
	if err != nil {
		t.Fatalf("ExtractPeaks: %v", err)
	}

	img, err := RenderConstellation(spec, peaks, cfg)
	if err != nil {
		t.Fatalf("RenderConstellation: %v", err)
	}
	if got := img.Bounds().Dx(); got != len(spec) {
		t.Errorf("width %d, want %d frames", got, len(spec))
	}
	if got := img.Bounds().Dy(); got != len(spec[0]) {
		t.Errorf("height %d, want %d bins", got, len(spec[0]))
	}
}

// TestRenderConstellationMarksPeaks checks the overlay actually draws: a render
// with peaks must differ from the same spectrogram without them, and differ at
// the pixels the peaks name.
func TestRenderConstellationMarksPeaks(t *testing.T) {
	cfg := testDSP()
	spec := spectrogramOf(t, musicLike(2, float64(cfg.DecodeSampleRate())), cfg)

	peaks, err := ExtractPeaks(spec, cfg)
	if err != nil {
		t.Fatalf("ExtractPeaks: %v", err)
	}
	if len(peaks) == 0 {
		t.Fatal("no peaks to draw")
	}

	bare, err := RenderConstellation(spec, nil, cfg)
	if err != nil {
		t.Fatalf("RenderConstellation: %v", err)
	}
	marked, err := RenderConstellation(spec, peaks, cfg)
	if err != nil {
		t.Fatalf("RenderConstellation: %v", err)
	}

	height := marked.Bounds().Dy()
	var drawn int
	for _, p := range peaks {
		x := int(p.Time/cfg.FrameDuration() + 0.5)
		y := height - 1 - int(p.Freq+0.5)
		if x < 0 || x >= marked.Bounds().Dx() || y < 0 || y >= height {
			continue
		}
		if marked.RGBAAt(x, y) == peakColor {
			drawn++
		}
	}
	if drawn == 0 {
		t.Error("no peak was drawn at its own coordinates")
	}

	if bytes.Equal(bare.Pix, marked.Pix) {
		t.Error("the overlay is identical to the bare spectrogram")
	}
	t.Logf("%d of %d peaks drawn on canvas", drawn, len(peaks))
}

// TestRenderConstellationIgnoresOutOfRange guards the coordinate conversion:
// a peak past the edge of the image must be skipped, not panic.
func TestRenderConstellationIgnoresOutOfRange(t *testing.T) {
	cfg := testDSP()
	spec := spectrogramOf(t, tone(1000, 1, float64(cfg.DecodeSampleRate()), 0.5), cfg)

	rogue := []Peak{
		{Time: -5, Freq: 10},
		{Time: 1e6, Freq: 10},
		{Time: 0.1, Freq: -20},
		{Time: 0.1, Freq: 99999},
	}
	if _, err := RenderConstellation(spec, rogue, cfg); err != nil {
		t.Fatalf("RenderConstellation: %v", err)
	}
}

func TestWriteConstellationPNGDecodes(t *testing.T) {
	cfg := testDSP()
	spec := spectrogramOf(t, musicLike(2, float64(cfg.DecodeSampleRate())), cfg)
	peaks, err := ExtractPeaks(spec, cfg)
	if err != nil {
		t.Fatalf("ExtractPeaks: %v", err)
	}

	var buf bytes.Buffer
	if err := WriteConstellationPNG(&buf, spec, peaks, cfg); err != nil {
		t.Fatalf("WriteConstellationPNG: %v", err)
	}
	if _, err := png.Decode(&buf); err != nil {
		t.Fatalf("the encoded PNG does not decode: %v", err)
	}
}

func TestSaveConstellationPNGCreatesDirectories(t *testing.T) {
	cfg := testDSP()
	spec := spectrogramOf(t, tone(1000, 1, float64(cfg.DecodeSampleRate()), 0.5), cfg)
	peaks, err := ExtractPeaks(spec, cfg)
	if err != nil {
		t.Fatalf("ExtractPeaks: %v", err)
	}

	path := filepath.Join(t.TempDir(), "nested", "constellation.png")
	if err := SaveConstellationPNG(path, spec, peaks, cfg); err != nil {
		t.Fatalf("SaveConstellationPNG: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() == 0 {
		t.Error("wrote an empty file")
	}
}

func TestRenderConstellationRejectsEmpty(t *testing.T) {
	cfg := testDSP()
	if _, err := RenderConstellation(nil, nil, cfg); err == nil {
		t.Error("RenderConstellation(nil): want an error")
	}
}

// TestDebugArtefact writes overlays for a human to look at. Skipped by default —
// CI has no use for the file, and the whole point is that someone sees it.
func TestDebugArtefact(t *testing.T) {
	if os.Getenv("SHAZAM_DEBUG_ARTEFACTS") == "" {
		t.Skip("set SHAZAM_DEBUG_ARTEFACTS=1 to write debug/*.png")
	}

	cfg := testDSP()
	fs := float64(cfg.DecodeSampleRate())

	fixtures := map[string][]float64{
		"constellation-music.png": musicLike(8, fs),
		"constellation-tone.png":  tone(1000, 4, fs, 0.8),
		"constellation-noise.png": noise(int(4*fs), 0.3, 1),
	}

	for name, signal := range fixtures {
		spec := spectrogramOf(t, signal, cfg)
		peaks, err := ExtractPeaks(spec, cfg)
		if err != nil {
			t.Fatalf("ExtractPeaks(%s): %v", name, err)
		}
		path := filepath.Join("debug", name)
		if err := SaveConstellationPNG(path, spec, peaks, cfg); err != nil {
			t.Fatalf("SaveConstellationPNG(%s): %v", name, err)
		}
		seconds := float64(len(spec)) * cfg.FrameDuration()
		t.Logf("wrote %s — %s", path, Summary(peaks, seconds))
	}
}
