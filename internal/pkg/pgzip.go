package pkg

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"hash/crc32"
	"io"
	"runtime"
	"sync"
)

const (
	gzipChunk  = 1 << 20
	gzipWindow = 32 << 10 // deflate's maximum back-reference distance
)

// parallelGzip writes a single gzip member whose deflate stream is compressed
// in chunks on every CPU, as pigz does. Each chunk is primed with the previous
// chunk's last 32 KiB as a preset dictionary and ends with a sync flush, so the
// concatenated chunks form one ordinary deflate stream. The output depends
// only on the input and level, not on the number of CPUs.
type parallelGzip struct {
	out    io.Writer
	level  int
	buf    []byte
	window []byte
	crc    uint32
	size   uint32 // ISIZE is the input length modulo 2^32
	queue  chan *gzipJob
	slots  chan struct{}
	done   chan struct{}
	mu     sync.Mutex
	err    error
	closed bool
}

type gzipJob struct {
	out   bytes.Buffer
	err   error
	ready chan struct{}
}

func newParallelGzip(out io.Writer, level int) (*parallelGzip, error) {
	xfl := byte(0)
	switch level {
	case gzip.BestCompression:
		xfl = 2
	case gzip.BestSpeed:
		xfl = 4
	}
	// No name or modification time; OS 3 is Unix.
	if _, err := out.Write([]byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, xfl, 3}); err != nil {
		return nil, err
	}
	workers := runtime.GOMAXPROCS(0)
	g := &parallelGzip{
		out: out, level: level, buf: make([]byte, 0, gzipChunk),
		queue: make(chan *gzipJob, workers), slots: make(chan struct{}, workers), done: make(chan struct{}),
	}
	go g.drain()
	return g, nil
}

func (g *parallelGzip) failed() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.err
}

func (g *parallelGzip) fail(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err == nil {
		g.err = err
	}
}

// drain writes finished chunks in their original order.
func (g *parallelGzip) drain() {
	defer close(g.done)
	for job := range g.queue {
		<-job.ready
		if g.failed() != nil {
			continue
		}
		if job.err != nil {
			g.fail(job.err)
			continue
		}
		if _, err := job.out.WriteTo(g.out); err != nil {
			g.fail(err)
		}
	}
}

func (g *parallelGzip) Write(p []byte) (int, error) {
	if err := g.failed(); err != nil {
		return 0, err
	}
	if g.closed {
		return 0, io.ErrClosedPipe
	}
	n := len(p)
	for len(p) > 0 {
		k := copy(g.buf[len(g.buf):cap(g.buf)], p)
		g.buf, p = g.buf[:len(g.buf)+k], p[k:]
		if len(g.buf) == cap(g.buf) {
			g.submit(false)
		}
	}
	return n, nil
}

func (g *parallelGzip) submit(last bool) {
	data, dict := g.buf, g.window
	g.crc = crc32.Update(g.crc, crc32.IEEETable, data)
	g.size += uint32(len(data))
	// Only the final chunk can be short, and nothing follows it.
	g.window = data[max(0, len(data)-gzipWindow):]
	g.buf = make([]byte, 0, gzipChunk)

	job := &gzipJob{ready: make(chan struct{})}
	g.slots <- struct{}{}
	go func() {
		defer func() { <-g.slots }()
		defer close(job.ready)
		w, err := flate.NewWriterDict(&job.out, g.level, dict)
		if err == nil {
			_, err = w.Write(data)
		}
		if err == nil {
			if last {
				err = w.Close()
			} else {
				err = w.Flush()
			}
		}
		job.err = err
	}()
	g.queue <- job
}

// Close compresses the remaining input, waits for every chunk and writes the
// gzip trailer. It must be called even after a failed Write.
func (g *parallelGzip) Close() error {
	if g.closed {
		return g.failed()
	}
	g.closed = true
	if g.failed() == nil {
		g.submit(true)
	}
	close(g.queue)
	<-g.done
	if err := g.failed(); err != nil {
		return err
	}
	trailer := binary.LittleEndian.AppendUint32(nil, g.crc)
	trailer = binary.LittleEndian.AppendUint32(trailer, g.size)
	_, err := g.out.Write(trailer)
	return err
}
