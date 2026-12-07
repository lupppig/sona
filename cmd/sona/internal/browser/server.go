package browser

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"sync"
	"time"
)

// writeTimeout bounds sending a command to a host that has stopped
// reading.
const writeTimeout = 2 * time.Second

// Browser is a connected browser and its routed tabs.
type Browser struct {
	// ID identifies the connection for Send. It is not reused while the
	// Server runs.
	ID int
	// Executable is the browser's executable path, as the host found it;
	// empty if it couldn't.
	Executable string
	State      State
}

// Server accepts connections from browser hosts on a Unix socket and
// tracks what each browser reports.
type Server struct {
	ln       net.Listener
	onChange func()
	log      *slog.Logger
	wg       sync.WaitGroup

	mu     sync.Mutex
	conns  map[int]*hostConn
	nextID int
	closed bool
}

type hostConn struct {
	conn    net.Conn
	writeMu sync.Mutex
	browser Browser // guarded by Server.mu
	// levels are the tabs' last reported levels and levelsAt when they
	// came; nil until the extension reports any. Guarded by Server.mu.
	levels   map[int]float32
	levelsAt time.Time
}

// staleLevels is how long reported levels stand. The extension reports
// 20 times a second while a tab plays, and silence once when it stops; a
// browser that has stopped reporting is taken to be silent.
const staleLevels = time.Second

// Listen starts a Server on the Unix socket at path, replacing a stale
// socket file left by a previous run. onChange is called, from the
// Server's goroutines, whenever a browser connects, reports, or goes.
//
// Only one app may listen at a time; the caller ensures that (Sona allows
// one instance per user). The socket file lives in a per-user directory,
// whose permissions decide who can connect.
func Listen(path string, onChange func(), log *slog.Logger) (*Server, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("browser: removing stale socket: %w", err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("browser: %w", err)
	}
	s := &Server{ln: ln, onChange: onChange, log: log, conns: map[int]*hostConn{}}
	s.wg.Add(1)
	go s.accept()
	return s, nil
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return // closed
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			c.Close()
			return
		}
		s.nextID++
		hc := &hostConn{conn: c, browser: Browser{ID: s.nextID}}
		s.conns[hc.browser.ID] = hc
		s.mu.Unlock()
		s.wg.Add(1)
		go s.serve(hc)
	}
}

// serve greets a host, so its extension reports its state, and reads its
// messages until it disconnects.
func (s *Server) serve(hc *hostConn) {
	defer s.wg.Done()
	defer func() {
		hc.conn.Close()
		s.mu.Lock()
		delete(s.conns, hc.browser.ID)
		s.mu.Unlock()
		s.onChange()
	}()
	if err := s.write(hc, []byte(`{"type":"hello"}`)); err != nil {
		return
	}
	sc := bufio.NewScanner(hc.conn)
	sc.Buffer(make([]byte, 64*1024), maxFrame)
	for sc.Scan() {
		var head struct {
			Type       string
			Executable string
			Version    int
		}
		if err := json.Unmarshal(sc.Bytes(), &head); err != nil {
			s.log.Warn("browser sent malformed message", "err", err)
			continue
		}
		switch head.Type {
		case "host":
			s.mu.Lock()
			hc.browser.Executable = head.Executable
			s.mu.Unlock()
		case "state":
			if head.Version != ProtocolVersion {
				s.log.Warn("browser extension speaks another protocol version; update Sona or the extension",
					"extension", head.Version, "app", ProtocolVersion)
				continue
			}
			var st State
			if err := json.Unmarshal(sc.Bytes(), &st); err != nil {
				s.log.Warn("browser sent malformed state", "err", err)
				continue
			}
			s.mu.Lock()
			hc.browser.State = st
			s.mu.Unlock()
		case "levels":
			// Levels come many times a second and change nothing but the
			// meters, which read them with TabLevels; they don't call
			// onChange.
			if head.Version != ProtocolVersion {
				continue
			}
			var m struct{ Levels map[int]float32 }
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				s.log.Warn("browser sent malformed levels", "err", err)
				continue
			}
			s.mu.Lock()
			if hc.levels == nil {
				hc.levels = map[int]float32{}
			}
			for id, l := range m.Levels {
				hc.levels[id] = max(0, min(1, l))
			}
			hc.levelsAt = time.Now()
			s.mu.Unlock()
			continue
		default:
			continue
		}
		s.onChange()
	}
	if err := sc.Err(); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.EOF) {
		s.log.Warn("browser connection failed", "err", err)
	}
}

// Browsers returns the connected browsers that have reported their state,
// in the order they connected.
func (s *Server) Browsers() []Browser {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Browser
	for _, hc := range s.conns {
		if hc.browser.State.Type == "" {
			continue
		}
		b := hc.browser
		b.State.Tabs = slices.Clone(b.State.Tabs)
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b Browser) int { return a.ID - b.ID })
	return out
}

// TabLevels returns the peak levels, linear in [0, 1], of the routed tabs
// of the browser with the given ID, by tab ID. A tab missing from the map
// is silent. It returns nil if the browser has never reported levels: an
// extension older than levels, or one that hasn't played anything yet.
func (s *Server) TabLevels(id int) map[int]float32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	hc := s.conns[id]
	if hc == nil || hc.levels == nil {
		return nil
	}
	out := make(map[int]float32, len(hc.levels))
	if time.Since(hc.levelsAt) > staleLevels {
		return out
	}
	for tab, l := range hc.levels {
		if l > 0 {
			out[tab] = l
		}
	}
	return out
}

// Send sends cmd to the browser with the given ID.
func (s *Server) Send(id int, cmd Command) error {
	msg, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	s.mu.Lock()
	hc := s.conns[id]
	s.mu.Unlock()
	if hc == nil {
		return fmt.Errorf("browser: browser %d is no longer connected", id)
	}
	return s.write(hc, msg)
}

func (s *Server) write(hc *hostConn, msg []byte) error {
	hc.writeMu.Lock()
	defer hc.writeMu.Unlock()
	hc.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err := hc.conn.Write(append(msg, '\n'))
	return err
}

// Close stops accepting connections, disconnects every browser and waits
// for the Server's goroutines. Hosts keep running and reconnect to the
// next app that listens.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	conns := make([]*hostConn, 0, len(s.conns))
	for _, hc := range s.conns {
		conns = append(conns, hc)
	}
	s.mu.Unlock()
	err := s.ln.Close()
	for _, hc := range conns {
		hc.conn.Close()
	}
	s.wg.Wait()
	return err
}
