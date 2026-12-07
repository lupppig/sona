//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/lupppig/sona"
)

var procWaitForMultipleObjects = kernel32.NewProc("WaitForMultipleObjects")

const (
	// DefaultCaptureLatency is the queue target of capture streams when
	// CaptureOptions.TargetLatency is zero. Windows delivers process
	// loopback audio in 10 ms packets, so this leaves about two packets of
	// headroom for scheduling jitter on either side.
	DefaultCaptureLatency = 30 * time.Millisecond

	// captureBufferDuration is the Windows-side capture buffer. It adds no
	// latency, because the loop drains it every packet; it only sets how
	// long the loop can be delayed before Windows discards audio.
	captureBufferDuration = 100 * time.Millisecond

	bufferFlagsDataDiscontinuity = 0x1
	synchronize                  = 0x00100000
)

// ErrProcessExited is reported by Capture.Err when the captured process
// ended.
var ErrProcessExited = errors.New("wasapi: captured process exited")

// CaptureOptions configures CaptureProcess.
type CaptureOptions struct {
	// Name labels the stream. Empty means the process's executable name.
	Name string
	// Format is the format Windows converts the captured audio to; zero
	// means 48 kHz stereo. Only one or two channels are supported, since
	// other layouts would need a channel mask the engine doesn't model.
	Format sona.Format
	// TargetLatency is the stream's queue target; zero means
	// DefaultCaptureLatency. See sona.StreamConfig.TargetLatency.
	TargetLatency time.Duration
	// Logger receives capture lifecycle messages. Nil discards them.
	Logger *slog.Logger
}

// Capture records the audio of one process and its child processes into a
// live sona.Stream, using WASAPI process loopback. Route the stream like
// any other to play the application's audio on other devices.
//
// Capturing does not stop the application playing on its own device:
// Windows gives Sona a copy. See docs/PLATFORM_SUPPORT.md.
//
// Capture runs until Close is called, the process exits, or the stream is
// closed. In the latter two cases it stops by itself, and Done is closed.
type Capture struct {
	pid    uint32
	stream *sona.Stream
	log    *slog.Logger

	stop atomic.Bool
	done chan struct{}
	err  error // set before done is closed

	mu     sync.Mutex
	client *audioStream // non-nil while open; guarded by mu

	// handles is what the loop waits on: the client's packet event and
	// the process. It lives in this heap object so the wait doesn't
	// allocate.
	handles [2]syscall.Handle
	// zeros stands in for packets Windows marks as silent.
	zeros []float32

	discontinuities atomic.Uint64
}

// CaptureProcess starts capturing process pid and the processes it starts,
// which matters for browsers that play audio from a child process. The
// capture's stream is opened in engine, unrouted.
//
// It needs a Windows build with process loopback (Microsoft documents
// build 20348 or later). Capturing the calling process is refused: routing
// that capture back to a device would feed Sona's output into itself.
func CaptureProcess(engine *sona.Engine, pid uint32, opts CaptureOptions) (*Capture, error) {
	if pid == uint32(os.Getpid()) {
		return nil, fmt.Errorf("wasapi: refusing to capture this process (pid %d): its output would feed back into the capture", pid)
	}
	if opts.Format == (sona.Format{}) {
		opts.Format = sona.Format{SampleRate: 48000, Channels: 2}
	}
	if err := opts.Format.Validate(); err != nil {
		return nil, err
	}
	if opts.Format.Channels > 2 {
		return nil, fmt.Errorf("%w: capture supports 1 or 2 channels, not %d", sona.ErrInvalidConfig, opts.Format.Channels)
	}
	if opts.TargetLatency == 0 {
		opts.TargetLatency = DefaultCaptureLatency
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	// The handle lets the loop notice the process exiting, and holding it
	// keeps the PID from being reused by another process meanwhile.
	proc, err := syscall.OpenProcess(synchronize|processQueryLimitedInformation, false, pid)
	if err != nil {
		return nil, fmt.Errorf("wasapi: open process %d: %w", pid, err)
	}
	if opts.Name == "" {
		opts.Name = filepath.Base(processImage(pid))
		if opts.Name == "." {
			opts.Name = fmt.Sprintf("process %d", pid)
		}
	}
	stream, err := engine.OpenStream(sona.StreamConfig{Name: opts.Name, Format: opts.Format, TargetLatency: opts.TargetLatency})
	if err != nil {
		syscall.CloseHandle(proc)
		return nil, err
	}

	c := &Capture{pid: pid, stream: stream, log: log, done: make(chan struct{})}
	c.handles[1] = proc
	ready := make(chan error, 1)
	go c.run(ready)
	if err := <-ready; err != nil {
		<-c.done
		return nil, fmt.Errorf("capture process %d: %w", pid, err)
	}
	log.Info("process capture started", "pid", pid, "name", opts.Name, "stream", stream.ID(), "format", opts.Format)
	return c, nil
}

// Stream returns the stream the captured audio is written to. It is closed
// when the capture ends.
func (c *Capture) Stream() *sona.Stream { return c.stream }

// ProcessID returns the captured process.
func (c *Capture) ProcessID() uint32 { return c.pid }

// Done is closed when the capture has ended and released its resources.
func (c *Capture) Done() <-chan struct{} { return c.done }

// Err reports why the capture ended once Done is closed: ErrProcessExited,
// sona.ErrClosed if the stream was closed, nil after Close, or a device
// error. Before Done is closed it returns nil.
func (c *Capture) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}

// Discontinuities counts the times Windows reported dropping captured
// audio because the capture thread fell behind.
func (c *Capture) Discontinuities() uint64 { return c.discontinuities.Load() }

// Close stops capturing, waits for the capture thread to finish and closes
// the stream. It is safe to call more than once and after the capture has
// ended by itself.
func (c *Capture) Close() error {
	c.stop.Store(true)
	c.mu.Lock()
	if c.client != nil {
		c.client.wake()
	}
	c.mu.Unlock()
	<-c.done
	return nil
}

// run owns the capture client for its whole life on one locked OS thread.
// On exit it closes the stream and the process handle.
func (c *Capture) run(ready chan<- error) {
	var err error
	started := false
	defer func() {
		c.stream.Close()
		syscall.CloseHandle(c.handles[1])
		if !started {
			ready <- err
		} else if err != nil && !c.stop.Load() {
			c.err = err
			c.log.Info("process capture ended", "pid", c.pid, "reason", err)
		}
		close(c.done)
	}()
	leave, err := enterMTA()
	if err != nil {
		return
	}
	defer leave()

	client, err := activateProcessLoopback(c.pid)
	if err != nil {
		return
	}
	f := c.stream.Format()
	s, err := initStream(client, f, channelMask(f.Channels), iidIAudioCaptureClient,
		streamFlagsLoopback|streamFlagsEventCallback, captureBufferDuration)
	if err != nil {
		return
	}
	c.mu.Lock()
	c.client = s
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.client = nil
		c.mu.Unlock()
		s.close()
	}()
	c.handles[0] = s.event
	c.zeros = silenceBuffer(f)

	revert := enterProAudio()
	defer revert()
	if err = s.start(); err != nil {
		return
	}
	started = true
	ready <- nil
	err = c.loop(s)
}

// loop moves captured packets into the stream until stopped. It does not
// allocate.
//
// Windows signals the event only while the process is playing. When it is
// silent no packets arrive, the stream's routes run dry, and they prebuffer
// again when the audio resumes.
func (c *Capture) loop(s *audioStream) error {
	for !c.stop.Load() {
		// The timeout only bounds how long a stalled client can delay
		// noticing stop; wake signals the event directly.
		r, callErr := c.wait()
		switch r {
		case 0: // packet event
		case 1:
			return ErrProcessExited
		case waitTimeout:
			continue
		default:
			return fmt.Errorf("wasapi: WaitForMultipleObjects: %w", callErr)
		}
		if err := c.drain(s); err != nil {
			return err
		}
	}
	return nil
}

// wait blocks until a packet is ready (0), the process exits (1), or two
// seconds pass (waitTimeout).
func (c *Capture) wait() (uintptr, syscall.Errno) {
	r, _, errno := syscall.SyscallN(procWaitForMultipleObjects.Addr(),
		2, uintptr(unsafe.Pointer(&c.handles[0])), 0, 2000)
	return r, errno
}

// drain writes every packet Windows has ready to the stream.
func (c *Capture) drain(s *audioStream) error {
	for {
		n, err := s.nextPacket()
		if err != nil || n == 0 {
			return err
		}
		buf, silent, err := s.captureBuffer()
		if err != nil {
			return err
		}
		frames := int(s.frames)
		if s.flags&bufferFlagsDataDiscontinuity != 0 {
			c.discontinuities.Add(1)
		}
		if silent {
			for rest := len(buf); rest > 0 && err == nil; {
				k := min(rest, len(c.zeros))
				err = c.stream.Write(c.zeros[:k])
				rest -= k
			}
		} else {
			err = c.stream.Write(buf)
		}
		if relErr := s.releaseCapture(frames); err == nil {
			err = relErr
		}
		if err != nil {
			return err
		}
	}
}

// silenceBuffer returns the zeros written in place of packets Windows
// marks silent. It is sized from the buffer Sona requested, because process
// loopback clients don't report a usable buffer size; drain writes larger
// packets in pieces.
func silenceBuffer(f sona.Format) []float32 {
	return make([]float32, int(captureBufferDuration.Seconds()*float64(f.SampleRate))*f.Channels)
}

// channelMask returns the WAVEFORMATEXTENSIBLE speaker mask for mono or
// stereo.
func channelMask(channels int) uint32 {
	const frontLeft, frontRight, frontCenter = 0x1, 0x2, 0x4
	if channels == 1 {
		return frontCenter
	}
	return frontLeft | frontRight
}
