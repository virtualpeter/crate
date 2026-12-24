// Package pbzx reads and writes Apple's pbzx payload container, the
// compressed payload format of macOS installer packages built with
// pkgbuild --compression latest. It includes the LZMA2 encoder and decoder
// it needs and has no dependencies outside the Go standard library.
//
// The container is the magic "pbzx", the chunk size, and then for each chunk
// its uncompressed size, its stored size and its data, all integers
// big-endian. A chunk is an independent .xz stream, or the raw bytes when
// compressing would not make it smaller.
//
// Source files, in reading order:
//
//	pbzx.go       the container and the parallel Writer
//	reader.go     sequential and random-access decoding
//	decode.go     xz and LZMA2 expansion
//	xz.go         the .xz file around each chunk
//	lzma_enc.go   the LZMA model, symbol coding and LZMA2 framing
//	optimum.go    the optimal parser, which chooses the symbols
//	mf_bt4.go     the match finder, which proposes matches to the parser
//	range_enc.go  the range coder and bit prices
package pbzx

import (
	"encoding/binary"
	"fmt"
	"io"
	"runtime"
	"sync"
)

// ChunkSize is the chunk size pkgbuild uses.
const ChunkSize = 16 << 20

const (
	minChunkSize = 1 << 10
	maxChunkSize = 1 << 28
	// maxWorkers caps the default worker count: each worker holds about
	// 80 MiB of encoder state plus its input and output buffers.
	maxWorkers = 8
	// recordHeader is a chunk's uncompressed and stored sizes.
	recordHeader = 16
)

// Options tunes a Writer. The zero value matches pkgbuild.
type Options struct {
	// Workers is how many chunks compress at once. The default is the
	// number of CPUs, at most 8, since each worker holds a match finder of
	// about 80 MiB. The output does not depend on it.
	Workers int
	// ChunkSize is the uncompressed size of each chunk, from 1 KiB to
	// 256 MiB. The default is ChunkSize.
	ChunkSize int
}

// Writer compresses what is written to it into the pbzx container.
//
// Write collects input into chunks. Each full chunk is compressed on its own
// goroutine, at most Options.Workers at a time, and a single drain goroutine
// writes the finished chunks to the destination in their original order.
// Memory is bounded: Write blocks while every worker is busy and the queue
// of finished chunks is full.
//
// Close must be called to write the last chunk, even after a failed Write.
// The first error, from compressing or from the destination, is kept and
// returned by every later Write and by Close. A Writer must not be used by
// two goroutines at once.
type Writer struct {
	out       io.Writer
	chunkSize int
	buf       []byte        // the chunk being filled by Write
	queue     chan *job     // submitted chunks, in input order, for drain
	slots     chan struct{} // one token per running compression
	done      chan struct{} // closed when drain has finished
	encoders  chan *encoder // idle encoders, kept for reuse
	buffers   chan []byte   // idle chunk buffers, kept for reuse
	mu        sync.Mutex    // guards err
	err       error
	closed    bool
}

// job is one chunk in flight. ready is closed once out or err is set.
type job struct {
	out   []byte
	err   error
	ready chan struct{}
}

// NewWriter returns a Writer with pkgbuild's parameters. It writes the
// container header at once.
func NewWriter(w io.Writer) (*Writer, error) {
	return NewWriterOptions(w, Options{})
}

// NewWriterOptions returns a Writer with the given options. It writes the
// container header at once.
func NewWriterOptions(w io.Writer, o Options) (*Writer, error) {
	if o.ChunkSize == 0 {
		o.ChunkSize = ChunkSize
	}
	if o.ChunkSize < minChunkSize || o.ChunkSize > maxChunkSize {
		return nil, fmt.Errorf("pbzx: chunk size %d is outside %d..%d", o.ChunkSize, minChunkSize, maxChunkSize)
	}
	if o.Workers <= 0 {
		o.Workers = min(runtime.GOMAXPROCS(0), maxWorkers)
	}
	header := binary.BigEndian.AppendUint64([]byte("pbzx"), uint64(o.ChunkSize))
	if _, err := w.Write(header); err != nil {
		return nil, err
	}
	pw := &Writer{
		out:       w,
		chunkSize: o.ChunkSize,
		queue:     make(chan *job, o.Workers),
		slots:     make(chan struct{}, o.Workers),
		done:      make(chan struct{}),
		encoders:  make(chan *encoder, o.Workers),
		// Enough for the chunk being filled, and the input and output of
		// every running and every queued chunk.
		buffers: make(chan []byte, 3*o.Workers+2),
	}
	pw.buf = pw.getBuf()
	go pw.drain()
	return pw, nil
}

// The pools are explicit free lists rather than sync.Pool: a sync.Pool is
// emptied by every garbage collection, and rebuilding 16 MiB buffers and
// 80 MiB encoders each time would double the peak memory.

// getBuf returns an empty buffer with room for a whole chunk.
func (w *Writer) getBuf() []byte {
	select {
	case b := <-w.buffers:
		return b[:0]
	default:
		return make([]byte, 0, w.chunkSize)
	}
}

// putBuf keeps b for reuse if it can hold a whole chunk and the pool has
// room; otherwise the garbage collector takes it.
func (w *Writer) putBuf(b []byte) {
	if cap(b) < w.chunkSize {
		return
	}
	select {
	case w.buffers <- b[:0]:
	default:
	}
}

func (w *Writer) getEncoder() *encoder {
	select {
	case e := <-w.encoders:
		return e
	default:
		return newEncoder()
	}
}

func (w *Writer) putEncoder(e *encoder) {
	select {
	case w.encoders <- e:
	default:
	}
}

// failed returns the first error, if any.
func (w *Writer) failed() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// fail records err unless an error is already recorded.
func (w *Writer) fail(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err == nil {
		w.err = err
	}
}

// drain writes finished chunks in their original order. After the first
// error it keeps receiving, so that submit never blocks, but writes nothing.
func (w *Writer) drain() {
	defer close(w.done)
	for j := range w.queue {
		<-j.ready
		switch {
		case w.failed() != nil:
		case j.err != nil:
			w.fail(j.err)
		default:
			if _, err := w.out.Write(j.out); err != nil {
				w.fail(err)
			}
		}
		w.putBuf(j.out)
	}
}

// Write buffers p, submitting each chunk as it fills. It returns an error
// recorded by an earlier chunk, or io.ErrClosedPipe after Close.
func (w *Writer) Write(p []byte) (int, error) {
	if err := w.failed(); err != nil {
		return 0, err
	}
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	n := len(p)
	for len(p) > 0 {
		k := copy(w.buf[len(w.buf):w.chunkSize], p)
		w.buf, p = w.buf[:len(w.buf)+k], p[k:]
		if len(w.buf) == w.chunkSize {
			w.submit()
		}
	}
	return n, nil
}

// submit hands the current buffer to a new worker and queues its job for
// drain. It blocks until a worker slot is free and the queue has room.
func (w *Writer) submit() {
	data := w.buf
	w.buf = w.getBuf()
	j := &job{ready: make(chan struct{})}
	w.slots <- struct{}{}
	go func() {
		defer func() { <-w.slots }()
		defer close(j.ready)
		j.out, j.err = w.compress(data)
	}()
	w.queue <- j
}

// compress builds one chunk record: the two sizes, then the .xz stream, or
// the raw data when the stream would not be smaller. The data buffer is
// recycled once it has been read.
//
// A panic in the encoder would be a bug. It is reported as an error, so the
// Writer fails instead of the whole program, and that encoder is discarded.
func (w *Writer) compress(data []byte) (out []byte, err error) {
	defer w.putBuf(data)
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("pbzx: encoder failure: %v", r)
		}
	}()
	e := w.getEncoder()
	out = w.getBuf()
	out = append(out, make([]byte, recordHeader)...)
	out = compressXZ(e, out, data)
	w.putEncoder(e)
	stored := len(out) - recordHeader
	if stored >= len(data) {
		// Installer reads a chunk whose stored size equals its
		// uncompressed size as raw bytes.
		out = append(out[:recordHeader], data...)
		stored = len(data)
	}
	binary.BigEndian.PutUint64(out, uint64(len(data)))
	binary.BigEndian.PutUint64(out[8:], uint64(stored))
	return out, nil
}

// Close submits the last, partial chunk, waits for every chunk to be
// written, and returns the first error. It does not close the destination.
// Calling Close again returns the same result.
func (w *Writer) Close() error {
	if w.closed {
		return w.failed()
	}
	w.closed = true
	if w.failed() == nil && len(w.buf) > 0 {
		w.submit()
	}
	close(w.queue)
	<-w.done
	return w.failed()
}

var _ io.WriteCloser = (*Writer)(nil)
