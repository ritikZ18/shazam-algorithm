package ingest_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ritikZ18/shazam-algorithm/backend-engine/internal/ingest"
)

func TestFindAudioFiltersAndSorts(t *testing.T) {
	dir := t.TempDir()

	write := func(rel string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Should be found.
	write("b.mp3")
	write("a.wav")
	write("c.FLAC") // extension matching is case-insensitive
	write("nested/deep/d.m4a")

	// Should not be.
	write("cover.jpg")
	write("notes.txt")
	write("playlist.m3u")
	write(".gitkeep")
	// filepath.Ext(".gitkeep") is ".gitkeep", not "" — a dotfile with no second
	// dot is all extension, which a naive "has an extension" check gets wrong.
	write(".hidden.mp3")
	// macOS leaves AppleDouble stubs beside real files. They carry the audio
	// extension, contain no audio, and would be one failure per track.
	write("._Track.mp3")
	write(".hiddendir/track.mp3")
	write("__MACOSX/track.mp3")

	found, err := ingest.FindAudio(context.Background(), dir)
	if err != nil {
		t.Fatalf("FindAudio: %v", err)
	}

	var got []string
	for _, p := range found {
		rel, _ := filepath.Rel(dir, p)
		got = append(got, filepath.ToSlash(rel))
	}

	want := []string{"a.wav", "b.mp3", "c.FLAC", "nested/deep/d.m4a"}
	if len(got) != len(want) {
		t.Fatalf("found %v, want %v", got, want)
	}
	// Sorted: an interrupted run resumed later should reach files in the same
	// order, and a progress report that jumps around is hard to read.
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("found %v, want %v (order matters)", got, want)
		}
	}
}

func TestFindAudioOnMissingDirectory(t *testing.T) {
	_, err := ingest.FindAudio(context.Background(), filepath.Join(t.TempDir(), "nope"))
	if err == nil {
		t.Fatal("a missing directory was accepted")
	}
}

func TestFindAudioHonoursCancellation(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 50; i++ {
		if err := os.WriteFile(filepath.Join(dir, string(rune('a'+i%26))+".mp3"),
			[]byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := ingest.FindAudio(ctx, dir); err == nil {
		t.Error("a cancelled walk returned no error")
	}
}
