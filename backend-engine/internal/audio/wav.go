package audio

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// WAVE format tags, from the RIFF specification.
const (
	wavFormatPCM        = 1
	wavFormatIEEEFloat  = 3
	wavFormatExtensible = 0xFFFE
)

// riffHeaderSize is "RIFF" + size + "WAVE"; chunks begin immediately after.
const riffHeaderSize = 12

// streamingSize marks a chunk whose length was unknown when the header was written.
// ffmpeg emits this when writing WAV to a pipe, because it cannot seek back to
// patch the real size in.
const streamingSize = 0xFFFFFFFF

// wavFormat is the subset of the fmt chunk this package acts on.
type wavFormat struct {
	Format        uint16
	Channels      int
	SampleRate    int
	BitsPerSample int
}

// blockAlign is the byte size of one frame across all channels.
func (f wavFormat) blockAlign() int { return f.Channels * f.BitsPerSample / 8 }

// peekWAVFormat reads the fmt chunk without consuming anything, so a caller that
// decides against the native path can still hand the whole stream to ffmpeg.
//
// It is bounded by the bufio buffer: fmt sits within the first few hundred bytes of
// any real file, and a WAV that buries it past 64 KiB is better off going to ffmpeg
// anyway.
func peekWAVFormat(br *bufio.Reader) (wavFormat, error) {
	buf, err := peekAvailable(br, br.Size())
	if err != nil {
		return wavFormat{}, err
	}
	if len(buf) < riffHeaderSize || !bytes.Equal(buf[0:4], []byte("RIFF")) || !bytes.Equal(buf[8:12], []byte("WAVE")) {
		return wavFormat{}, ErrMalformedWAV
	}

	for off := riffHeaderSize; off+8 <= len(buf); {
		id := buf[off : off+4]
		size := int64(binary.LittleEndian.Uint32(buf[off+4 : off+8]))
		body := off + 8

		if bytes.Equal(id, []byte("fmt ")) {
			end := body + int(size)
			if size == streamingSize || end > len(buf) {
				end = len(buf)
			}
			return parseWAVFormat(buf[body:end])
		}
		if size == streamingSize {
			break // an unsized chunk before fmt: nothing after it can be located
		}
		off = body + int(size) + int(size&1) // chunks are word-aligned
	}
	return wavFormat{}, ErrMalformedWAV
}

// peekAvailable returns up to n buffered bytes, treating a short read as success:
// a small file is not an error, it is just short.
func peekAvailable(br *bufio.Reader, n int) ([]byte, error) {
	b, err := br.Peek(n)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return nil, err
	}
	return b, nil
}

// parseWAVFormat decodes a fmt chunk body.
func parseWAVFormat(b []byte) (wavFormat, error) {
	if len(b) < 16 {
		return wavFormat{}, fmt.Errorf("%w: fmt chunk is %d bytes, need 16", ErrMalformedWAV, len(b))
	}
	f := wavFormat{
		Format:        binary.LittleEndian.Uint16(b[0:2]),
		Channels:      int(binary.LittleEndian.Uint16(b[2:4])),
		SampleRate:    int(binary.LittleEndian.Uint32(b[4:8])),
		BitsPerSample: int(binary.LittleEndian.Uint16(b[14:16])),
	}

	// WAVE_FORMAT_EXTENSIBLE hides the real tag in the first two bytes of the
	// SubFormat GUID, 24 bytes into the chunk. Multichannel and 24-bit files
	// routinely use it, so treating 0xFFFE as unsupported rejects valid audio.
	if f.Format == wavFormatExtensible {
		if len(b) < 26 {
			return wavFormat{}, fmt.Errorf("%w: extensible fmt chunk is truncated", ErrMalformedWAV)
		}
		f.Format = binary.LittleEndian.Uint16(b[24:26])
	}

	switch {
	case f.Channels <= 0:
		return wavFormat{}, fmt.Errorf("%w: %d channels", ErrMalformedWAV, f.Channels)
	case f.SampleRate <= 0:
		return wavFormat{}, fmt.Errorf("%w: sample rate %d", ErrMalformedWAV, f.SampleRate)
	}
	if _, err := sampleReader(f); err != nil {
		return wavFormat{}, err
	}
	return f, nil
}

// decodeWAV parses a RIFF/WAVE stream into mono PCM.
//
// It iterates the chunk list rather than assuming fmt at offset 12 and data at 36.
// Real files carry LIST, fact, bext, id3 and cue chunks in any order, and files
// written to a pipe declare no sizes at all.
func decodeWAV(r io.Reader, maxBytes int64) (*AudioData, error) {
	var hdr [riffHeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, fmt.Errorf("%w: reading RIFF header: %v", ErrMalformedWAV, err)
	}
	if !bytes.Equal(hdr[0:4], []byte("RIFF")) || !bytes.Equal(hdr[8:12], []byte("WAVE")) {
		return nil, fmt.Errorf("%w: not a RIFF/WAVE stream", ErrMalformedWAV)
	}

	var (
		format wavFormat
		known  bool
	)
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, fmt.Errorf("%w: no data chunk", ErrMalformedWAV)
			}
			return nil, fmt.Errorf("%w: reading chunk header: %v", ErrMalformedWAV, err)
		}
		id := ch[0:4]
		size := int64(binary.LittleEndian.Uint32(ch[4:8]))

		switch {
		case bytes.Equal(id, []byte("fmt ")):
			if size < 16 || size > 1<<16 {
				return nil, fmt.Errorf("%w: implausible fmt chunk size %d", ErrMalformedWAV, size)
			}
			body := make([]byte, size)
			if _, err := io.ReadFull(r, body); err != nil {
				return nil, fmt.Errorf("%w: reading fmt chunk: %v", ErrMalformedWAV, err)
			}
			f, err := parseWAVFormat(body)
			if err != nil {
				return nil, err
			}
			format, known = f, true
			if err := skipPad(r, size); err != nil {
				return nil, err
			}

		case bytes.Equal(id, []byte("data")):
			if !known {
				return nil, fmt.Errorf("%w: data chunk precedes fmt chunk", ErrMalformedWAV)
			}
			// A declared size of zero or streamingSize means "to the end of the
			// stream", and a size larger than what follows means the file was
			// truncated. Limiting the read covers all three without branching, and
			// a truncated file still yields the audio it does contain.
			limit := size
			if size == 0 || size == streamingSize || limit > maxBytes {
				limit = maxBytes
			}
			raw, err := io.ReadAll(io.LimitReader(r, limit))
			if err != nil {
				// Hitting the input cap is a size problem, not a format problem;
				// mislabelling it as malformed would send callers down the wrong path.
				if errors.Is(err, ErrInputTooLarge) {
					return nil, err
				}
				return nil, fmt.Errorf("%w: reading data chunk: %v", ErrMalformedWAV, err)
			}
			return samplesFromRaw(raw, format)

		default:
			if size == streamingSize {
				return nil, fmt.Errorf("%w: unsized %q chunk before data", ErrMalformedWAV, id)
			}
			if _, err := io.CopyN(io.Discard, r, size+(size&1)); err != nil {
				return nil, fmt.Errorf("%w: skipping %q chunk: %v", ErrMalformedWAV, id, err)
			}
		}
	}
}

// skipPad consumes the alignment byte that follows an odd-sized chunk.
func skipPad(r io.Reader, size int64) error {
	if size&1 == 0 {
		return nil
	}
	if _, err := io.CopyN(io.Discard, r, 1); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: skipping pad byte: %v", ErrMalformedWAV, err)
	}
	return nil
}

// sampleReader returns the decoder for a format's sample encoding, or an error if
// the combination is unsupported.
func sampleReader(f wavFormat) (func([]byte) float64, error) {
	switch f.Format {
	case wavFormatPCM:
		switch f.BitsPerSample {
		case 8:
			// 8-bit PCM is unsigned with a midpoint of 128, unlike every wider depth.
			return func(b []byte) float64 { return (float64(b[0]) - scale8) / scale8 }, nil
		case 16:
			return func(b []byte) float64 {
				return float64(int16(binary.LittleEndian.Uint16(b))) / scale16
			}, nil
		case 24:
			return func(b []byte) float64 {
				u := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
				if u&0x800000 != 0 {
					u |= 0xFF000000 // sign-extend into the fourth byte
				}
				return float64(int32(u)) / scale24
			}, nil
		case 32:
			return func(b []byte) float64 {
				return float64(int32(binary.LittleEndian.Uint32(b))) / scale32
			}, nil
		}
	case wavFormatIEEEFloat:
		switch f.BitsPerSample {
		case 32:
			return func(b []byte) float64 {
				return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
			}, nil
		case 64:
			return func(b []byte) float64 {
				return math.Float64frombits(binary.LittleEndian.Uint64(b))
			}, nil
		}
	}
	return nil, fmt.Errorf("audio: unsupported WAV encoding (format %d, %d-bit)", f.Format, f.BitsPerSample)
}

// samplesFromRaw converts a data chunk into mono float64 samples.
func samplesFromRaw(raw []byte, f wavFormat) (*AudioData, error) {
	read, err := sampleReader(f)
	if err != nil {
		return nil, err
	}
	width := f.BitsPerSample / 8
	align := f.blockAlign()

	// Drop any trailing partial frame; a truncated file should lose its last frame,
	// not shift every channel by one sample.
	usable := len(raw) - len(raw)%align
	if usable <= 0 {
		return nil, ErrNoAudio
	}

	interleaved := make([]float64, usable/width)
	for i := range interleaved {
		interleaved[i] = clampUnit(read(raw[i*width : (i+1)*width]))
	}
	return newAudioData(downmix(interleaved, f.Channels), f.SampleRate, f.Channels), nil
}

// WriteWAV writes mono 16-bit PCM. It exists so tests and the debug tooling can
// round-trip audio without an ffmpeg dependency; the pipeline never writes audio.
//
// 16 bits is the round-trip depth because the conversion scales are powers of two:
// any sample that survived a 16-bit decode re-encodes to the identical value.
func WriteWAV(w io.Writer, a *AudioData) error {
	const (
		channels = 1
		bits     = 16
	)
	dataSize := len(a.Samples) * bits / 8
	if int64(dataSize) > math.MaxUint32-riffHeaderSize-24 {
		return fmt.Errorf("audio: %d samples exceed the WAV size field", len(a.Samples))
	}
	if a.SampleRate <= 0 {
		return fmt.Errorf("audio: cannot write WAV with sample rate %d", a.SampleRate)
	}

	bw := bufio.NewWriter(w)
	put := func(vs ...any) {
		for _, v := range vs {
			_ = binary.Write(bw, binary.LittleEndian, v)
		}
	}

	bw.WriteString("RIFF")
	put(uint32(36 + dataSize))
	bw.WriteString("WAVE")

	bw.WriteString("fmt ")
	put(uint32(16), uint16(wavFormatPCM), uint16(channels), uint32(a.SampleRate),
		uint32(a.SampleRate*channels*bits/8), uint16(channels*bits/8), uint16(bits))

	bw.WriteString("data")
	put(uint32(dataSize))
	for _, s := range a.Samples {
		put(encodeInt16(s))
	}
	return bw.Flush()
}

// encodeInt16 quantises a normalised sample, clamping at the asymmetric positive
// bound so full scale does not wrap to negative.
func encodeInt16(v float64) int16 {
	n := math.Round(clampUnit(v) * scale16)
	if n > math.MaxInt16 {
		return math.MaxInt16
	}
	if n < math.MinInt16 {
		return math.MinInt16
	}
	return int16(n)
}
