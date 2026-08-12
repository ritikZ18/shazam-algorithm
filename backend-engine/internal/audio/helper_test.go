package audio

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// This file builds WAV bytes in memory so the test suite carries no binary
// fixtures. Every encoding, chunk layout and malformation the parser claims to
// handle is constructed here rather than committed, which keeps the cases readable
// and lets a failure point at the exact byte that was wrong.

// rawChunk is an arbitrary chunk inserted into the stream to exercise the parser's
// chunk walking.
type rawChunk struct {
	id   string
	body []byte
}

// wavBuilder assembles a RIFF/WAVE stream with full control over the parts that
// real-world files vary in.
type wavBuilder struct {
	format     uint16 // wavFormatPCM or wavFormatIEEEFloat
	channels   int
	sampleRate int
	bits       int
	extensible bool       // wrap the tag in WAVE_FORMAT_EXTENSIBLE
	before     []rawChunk // chunks emitted between fmt and data
	beforeFmt  []rawChunk // chunks emitted before fmt
	sizeField  int64      // data chunk size field; -1 means "write the real size"
	frames     [][]float64
}

func newWAVBuilder(sampleRate, channels int) *wavBuilder {
	return &wavBuilder{
		format:     wavFormatPCM,
		channels:   channels,
		sampleRate: sampleRate,
		bits:       16,
		sizeField:  -1,
	}
}

// mono fills the builder with a single-channel signal.
func (b *wavBuilder) mono(samples []float64) *wavBuilder {
	b.channels = 1
	b.frames = make([][]float64, len(samples))
	for i, s := range samples {
		b.frames[i] = []float64{s}
	}
	return b
}

// interleave fills the builder with one slice per channel.
func (b *wavBuilder) interleave(channels ...[]float64) *wavBuilder {
	b.channels = len(channels)
	b.frames = make([][]float64, len(channels[0]))
	for i := range b.frames {
		frame := make([]float64, len(channels))
		for c, ch := range channels {
			frame[c] = ch[i]
		}
		b.frames[i] = frame
	}
	return b
}

func (b *wavBuilder) encoding(format uint16, bits int) *wavBuilder {
	b.format, b.bits = format, bits
	return b
}

// bytes takes a testing.TB rather than a *testing.T so fuzz seed corpora can build
// fixtures with the *testing.F they already have.
func (b *wavBuilder) bytes(tb testing.TB) []byte {
	tb.Helper()

	var data bytes.Buffer
	for _, frame := range b.frames {
		for _, v := range frame {
			data.Write(encodeSample(tb, v, b.format, b.bits))
		}
	}

	var body bytes.Buffer
	for _, c := range b.beforeFmt {
		writeChunk(&body, c.id, c.body)
	}
	writeChunk(&body, "fmt ", b.fmtChunk())
	for _, c := range b.before {
		writeChunk(&body, c.id, c.body)
	}

	size := int64(data.Len())
	if b.sizeField >= 0 {
		size = b.sizeField
	}
	body.WriteString("data")
	_ = binary.Write(&body, binary.LittleEndian, uint32(size))
	body.Write(data.Bytes())

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(4+body.Len()))
	out.WriteString("WAVE")
	out.Write(body.Bytes())
	return out.Bytes()
}

func (b *wavBuilder) fmtChunk() []byte {
	tag := b.format
	if b.extensible {
		tag = wavFormatExtensible
	}
	var f bytes.Buffer
	blockAlign := b.channels * b.bits / 8
	_ = binary.Write(&f, binary.LittleEndian, tag)
	_ = binary.Write(&f, binary.LittleEndian, uint16(b.channels))
	_ = binary.Write(&f, binary.LittleEndian, uint32(b.sampleRate))
	_ = binary.Write(&f, binary.LittleEndian, uint32(b.sampleRate*blockAlign))
	_ = binary.Write(&f, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&f, binary.LittleEndian, uint16(b.bits))
	if b.extensible {
		_ = binary.Write(&f, binary.LittleEndian, uint16(22))     // cbSize
		_ = binary.Write(&f, binary.LittleEndian, uint16(b.bits)) // valid bits
		_ = binary.Write(&f, binary.LittleEndian, uint32(0))      // channel mask
		// SubFormat GUID: the real tag followed by the fixed KSDATAFORMAT suffix.
		_ = binary.Write(&f, binary.LittleEndian, b.format)
		f.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00,
			0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71})
	}
	return f.Bytes()
}

// writeChunk emits a chunk with the pad byte odd sizes require.
func writeChunk(w *bytes.Buffer, id string, body []byte) {
	w.WriteString(id)
	_ = binary.Write(w, binary.LittleEndian, uint32(len(body)))
	w.Write(body)
	if len(body)%2 == 1 {
		w.WriteByte(0)
	}
}

func encodeSample(tb testing.TB, v float64, format uint16, bits int) []byte {
	tb.Helper()
	buf := make([]byte, bits/8)
	switch {
	case format == wavFormatPCM && bits == 8:
		buf[0] = byte(clampInt(math.Round(v*scale8)+scale8, 0, 255))
	case format == wavFormatPCM && bits == 16:
		binary.LittleEndian.PutUint16(buf, uint16(int16(clampInt(math.Round(v*scale16), math.MinInt16, math.MaxInt16))))
	case format == wavFormatPCM && bits == 24:
		n := int32(clampInt(math.Round(v*scale24), -scale24, scale24-1))
		buf[0], buf[1], buf[2] = byte(n), byte(n>>8), byte(n>>16)
	case format == wavFormatPCM && bits == 32:
		binary.LittleEndian.PutUint32(buf, uint32(int32(clampInt(math.Round(v*scale32), math.MinInt32, math.MaxInt32))))
	case format == wavFormatIEEEFloat && bits == 32:
		binary.LittleEndian.PutUint32(buf, math.Float32bits(float32(v)))
	case format == wavFormatIEEEFloat && bits == 64:
		binary.LittleEndian.PutUint64(buf, math.Float64bits(v))
	default:
		tb.Fatalf("test helper cannot encode format %d at %d bits", format, bits)
	}
	return buf
}

// newTestReader wraps bytes in the same buffered reader Decode uses, so tests
// exercise the real peek window rather than an unbounded one.
func newTestReader(data []byte) *bufio.Reader {
	return bufio.NewReaderSize(bytes.NewReader(data), 64<<10)
}

func clampInt(v, lo, hi float64) int64 {
	if v < lo {
		return int64(lo)
	}
	if v > hi {
		return int64(hi)
	}
	return int64(v)
}

// sine generates a normalised tone, the signal every DSP stage is checked against
// because its spectrum and peak amplitude are known exactly.
func sine(freq, seconds float64, sampleRate int, amplitude float64) []float64 {
	n := int(seconds * float64(sampleRate))
	out := make([]float64, n)
	for i := range out {
		out[i] = amplitude * math.Sin(2*math.Pi*freq*float64(i)/float64(sampleRate))
	}
	return out
}

// silence is a run of zero samples, used to build clips of a precise duration where
// the content does not matter.
func silence(seconds float64, sampleRate int) []float64 {
	return make([]float64, int(seconds*float64(sampleRate)))
}
