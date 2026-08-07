package dsp

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
)

// dynamicRangeDB is how far below the loudest bin still gets colour. Everything
// quieter clamps to the bottom of the map.
//
// 80 dB is roughly the range of a good recording. Wider washes the image out
// with noise floor; narrower crushes the harmonics that make a spectrogram
// readable as music.
const dynamicRangeDB = 80.0

// RenderSpectrogram draws a magnitude spectrogram: time on X, frequency on Y with
// low frequencies at the bottom, log magnitude through a perceptual colormap.
//
// This exists to be looked at. A spectrogram is the first point in the pipeline
// where a mistake becomes visible rather than merely producing worse numbers —
// aliasing, an off-by-one in framing and a wrong window all look obviously wrong
// here and are nearly undetectable in a unit test written against the same
// misunderstanding that caused them.
func RenderSpectrogram(spec [][]float64) (*image.RGBA, error) {
	if len(spec) == 0 || len(spec[0]) == 0 {
		return nil, fmt.Errorf("dsp: cannot render an empty spectrogram")
	}

	width := len(spec)
	height := len(spec[0])

	// Peak first: the map is relative, so a quiet recording and a loud one both
	// use the full colour range rather than one rendering as a black rectangle.
	peak := 0.0
	for _, frame := range spec {
		for _, m := range frame {
			if m > peak {
				peak = m
			}
		}
	}
	if peak <= 0 {
		peak = 1 // silence: everything floors, which is the honest picture
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	floorDB := -dynamicRangeDB

	for x, frame := range spec {
		for b, m := range frame {
			// 20*log10 of the ratio to peak. The epsilon keeps a digital-silence
			// bin from becoming -Inf.
			db := 20 * math.Log10(m/peak+1e-12)
			norm := (db - floorDB) / dynamicRangeDB
			norm = math.Max(0, math.Min(1, norm))

			// Bin 0 at the bottom: frequency increasing upward is how every
			// other tool draws this, and flipping it makes the image unreadable
			// to anyone comparing against one.
			y := height - 1 - b
			img.Set(x, y, viridis(norm))
		}
	}
	return img, nil
}

// WriteSpectrogramPNG renders and encodes in one step.
func WriteSpectrogramPNG(w io.Writer, spec [][]float64) error {
	img, err := RenderSpectrogram(spec)
	if err != nil {
		return err
	}
	return png.Encode(w, img)
}

// SaveSpectrogramPNG writes to path, creating parent directories as needed.
func SaveSpectrogramPNG(path string, spec [][]float64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("dsp: creating %s: %w", filepath.Dir(path), err)
	}
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("dsp: creating %s: %w", path, err)
	}
	defer f.Close()

	if err := WriteSpectrogramPNG(f, spec); err != nil {
		return err
	}
	return f.Close()
}

// DebugPath is where the --debug flag drops rendered artefacts.
func DebugPath(name string) string { return filepath.Join("debug", name) }

// SpectrogramSummary is a one-line description used in CLI output and test logs.
func SpectrogramSummary(spec [][]float64, cfg config.DSP) string {
	if len(spec) == 0 {
		return "empty spectrogram"
	}
	return fmt.Sprintf("%d frames x %d bins, %.1fs, %.1f Hz/bin, %.1f ms/frame",
		len(spec), len(spec[0]),
		float64(len(spec))*cfg.FrameDuration(),
		cfg.BinWidth(),
		cfg.FrameDuration()*1000)
}

// viridisStops are the control points of matplotlib's viridis.
//
// Perceptually uniform and monotonic in lightness, which is the property that
// matters: a plain hue ramp invents bands that are not in the data, and jet in
// particular produces a bright yellow ridge either side of a peak that reads as
// structure.
var viridisStops = [...][3]float64{
	{68, 1, 84},
	{72, 40, 120},
	{62, 74, 137},
	{49, 104, 142},
	{38, 130, 142},
	{31, 158, 137},
	{53, 183, 121},
	{109, 205, 89},
	{253, 231, 37},
}

func viridis(t float64) color.RGBA {
	t = math.Max(0, math.Min(1, t))
	last := len(viridisStops) - 1

	scaled := t * float64(last)
	i := int(scaled)
	if i >= last {
		s := viridisStops[last]
		return color.RGBA{uint8(s[0]), uint8(s[1]), uint8(s[2]), 255}
	}

	frac := scaled - float64(i)
	lo, hi := viridisStops[i], viridisStops[i+1]
	return color.RGBA{
		R: uint8(lo[0] + (hi[0]-lo[0])*frac),
		G: uint8(lo[1] + (hi[1]-lo[1])*frac),
		B: uint8(lo[2] + (hi[2]-lo[2])*frac),
		A: 255,
	}
}
