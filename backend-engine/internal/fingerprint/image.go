package fingerprint

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/config"
	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/dsp"
)

// peakColor is drawn over the viridis spectrogram. Red because viridis has no
// red anywhere along its ramp — a marker in any colour the map already uses
// disappears into whichever magnitude happens to share it.
var peakColor = color.RGBA{R: 255, G: 40, B: 90, A: 255}

// RenderConstellation draws the spectrogram with its extracted peaks on top.
//
// This is the single most valuable debugging artefact in the project. Peaks
// should sit on visible spectral ridges; if they are scattered across the image
// the threshold is wrong, and if they cluster in one horizontal strip the band
// definitions are. Neither failure is visible in a density number, and both are
// obvious here in about a second.
func RenderConstellation(spec [][]float64, peaks []Peak, cfg config.DSP) (*image.RGBA, error) {
	img, err := dsp.RenderSpectrogram(spec)
	if err != nil {
		return nil, err
	}

	bounds := img.Bounds()
	height := bounds.Dy()
	frameDuration := cfg.FrameDuration()

	for _, p := range peaks {
		x := int(p.Time/frameDuration + 0.5)
		// Same flip as the spectrogram: bin 0 at the bottom.
		y := height - 1 - int(p.Freq+0.5)
		if x < 0 || x >= bounds.Dx() || y < 0 || y >= height {
			continue
		}
		// A plus rather than a single pixel: on a 4000-frame render a lone pixel
		// is invisible, and a filled square hides the ridge underneath it.
		img.Set(x, y, peakColor)
		for _, d := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			nx, ny := x+d[0], y+d[1]
			if nx >= 0 && nx < bounds.Dx() && ny >= 0 && ny < height {
				img.Set(nx, ny, peakColor)
			}
		}
	}
	return img, nil
}

// WriteConstellationPNG renders and encodes in one step.
func WriteConstellationPNG(w io.Writer, spec [][]float64, peaks []Peak, cfg config.DSP) error {
	img, err := RenderConstellation(spec, peaks, cfg)
	if err != nil {
		return err
	}
	return png.Encode(w, img)
}

// SaveConstellationPNG writes to path, creating parent directories as needed.
func SaveConstellationPNG(path string, spec [][]float64, peaks []Peak, cfg config.DSP) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("fingerprint: creating %s: %w", filepath.Dir(path), err)
	}
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("fingerprint: creating %s: %w", path, err)
	}
	defer f.Close()

	if err := WriteConstellationPNG(f, spec, peaks, cfg); err != nil {
		return err
	}
	return f.Close()
}
