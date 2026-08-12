package ingest

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/audio"
)

// FindAudio lists the audio files under root, recursively.
//
// Returned sorted, which matters more than it looks: an interrupted run resumed
// later should reach files in the same order, and a progress report that jumps
// around is hard to read. Directory order from the filesystem is neither stable
// nor meaningful.
func FindAudio(ctx context.Context, root string) ([]string, error) {
	var found []string

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// The root failing is fatal. A mistyped path would otherwise walk
			// nothing, report zero files and look like a successful run over an
			// empty directory — which is exactly the wrong answer to give someone
			// who thinks they just indexed their library.
			if path == root {
				return err
			}
			// Deeper down it is not. One unreadable directory in a large library
			// should cost that subtree, not the run.
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		if d.IsDir() {
			if isHiddenOrSystem(d.Name()) && path != root {
				return fs.SkipDir
			}
			return nil
		}
		// Hidden files are skipped even with an audio extension. macOS leaves
		// "._Track.mp3" AppleDouble stubs beside real files; they carry the
		// extension, contain no audio, and would be one failure per track.
		if isHiddenOrSystem(d.Name()) {
			return nil
		}
		if !audio.IsSupportedFile(path) {
			return nil
		}
		found = append(found, path)
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Strings(found)
	return found, nil
}

// isHiddenOrSystem reports whether a name should be skipped outright.
func isHiddenOrSystem(name string) bool {
	if name == "" {
		return true
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	// Windows and macOS scatter these through music directories.
	switch strings.ToLower(name) {
	case "$recycle.bin", "system volume information", "__macosx", "desktop.ini", "thumbs.db":
		return true
	}
	return false
}

// statSize returns a file's size, or zero if it cannot be read. Used only for
// progress reporting, where a missing size is not worth an error.
func statSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.Size()
}
