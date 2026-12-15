package slim

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/brassy/player"
	"github.com/brassy/player/audio"
	"github.com/brassy/player/decode"
)

// Config is what the client connects as and to.
type Config struct {
	// Server is "host" or "host:port"; empty finds one by discovery.
	Server string
	// Name is the player name servers show.
	Name string
	// MAC identifies the player to the server.
	MAC     net.HardwareAddr
	MaxRate int
	// Log is the logger for the client and its engine; nil uses zerolog's
	// global logger as it is when New runs. Only New reads it: SetConfig
	// keeps the logger the client has.
	Log *zerolog.Logger
}

// Status is the client's state, for display.
type Status struct {
	Connected bool
	Searching bool
	Server    Server
	Err       string
	Output    player.State
}

// Timings.
var (
	retryDelay   = 3 * time.Second
	readTimeout  = 35 * time.Second // the server asks for status every 5 s
	writeTimeout = 5 * time.Second
	heartbeat    = time.Second
	discoverWait = 2 * time.Second
)

// Client is a Slimproto player.
type Client struct {
	engine *player.Engine
	log    zerolog.Logger
	start  time.Time
	// OnChange is called after the state changes; it must not block.
	OnChange func()

	wmu sync.Mutex // serializes writes

	mu       sync.Mutex
	cfg      Config
	conn     net.Conn
	server   Server
	redirect netip.Addr // a server the current one sent us to (serv)
	streams  []*stream
	received atomic.Uint64
	err      string
	search   bool
}

// stream is an audio stream being fetched and decoded.
type stream struct {
	cancel context.CancelFunc
	bytes  atomic.Uint64
}

// New creates a client.
func New(cfg Config) *Client {
	if cfg.MaxRate == 0 {
		cfg.MaxRate = 192000
	}
	base := log.Logger
	if cfg.Log != nil {
		base = *cfg.Log
	}
	// Both derive from base: a repeated key would be appended, not replaced.
	e := player.NewEngine()
	e.Log = base.With().Str("component", "player").Logger()
	return &Client{
		engine: e,
		log:    base.With().Str("component", "slim").Logger(),
		start:  time.Now(),
		cfg:    cfg,
	}
}

// SetConfig changes the server or name and reconnects.
func (c *Client) SetConfig(cfg Config) {
	c.mu.Lock()
	if cfg.MaxRate == 0 {
		cfg.MaxRate = c.cfg.MaxRate
	}
	c.cfg = cfg
	c.redirect = netip.Addr{}
	conn := c.conn
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

// Status returns the current state.
func (c *Client) Status() Status {
	c.mu.Lock()
	st := Status{Connected: c.conn != nil, Searching: c.search, Server: c.server, Err: c.err}
	c.mu.Unlock()
	st.Output = c.engine.State()
	return st
}

// MAC is the player's id on the server.
func (c *Client) MAC() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.MAC.String()
}

func (c *Client) changed() {
	if c.OnChange != nil {
		c.OnChange()
	}
}

// Run connects and serves until ctx is cancelled, reconnecting as needed.
// Playback carries on from the buffers while the connection is down.
func (c *Client) Run(ctx context.Context) {
	go c.events(ctx)
	go c.heartbeat(ctx)
	for ctx.Err() == nil {
		srv, port, err := c.resolve(ctx)
		if err == nil {
			err = c.session(ctx, srv, port)
		}
		c.mu.Lock()
		c.conn, c.search = nil, false
		if err != nil && ctx.Err() == nil {
			c.err = err.Error()
			c.log.Warn().Err(err).Msg("connection failed")
		}
		c.mu.Unlock()
		c.changed()
		select {
		case <-ctx.Done():
		case <-time.After(retryDelay):
		}
	}
	c.flush()
}

// resolve finds the server to connect to and its control port.
func (c *Client) resolve(ctx context.Context) (Server, int, error) {
	c.mu.Lock()
	want, redirect := c.cfg.Server, c.redirect
	c.search = want == "" && !redirect.IsValid()
	c.mu.Unlock()
	c.changed()
	if redirect.IsValid() {
		return c.describe(ctx, redirect), Port, nil
	}
	if want != "" {
		host, port := want, Port
		if h, p, err := net.SplitHostPort(want); err == nil {
			n, err := strconv.Atoi(p)
			if err != nil {
				return Server{}, 0, fmt.Errorf("bad server port in %q", want)
			}
			host, port = h, n
		}
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
		if err != nil || len(addrs) == 0 {
			return Server{}, 0, fmt.Errorf("cannot resolve %s: %w", host, err)
		}
		return c.describe(ctx, addrs[0].Unmap()), port, nil
	}
	found, err := Discover(ctx, netip.Addr{}, discoverWait)
	if err != nil {
		return Server{}, 0, err
	}
	if len(found) == 0 {
		return Server{}, 0, errors.New("no server found")
	}
	return found[0], Port, nil
}

// describe asks a known server for its name and HTTP port.
func (c *Client) describe(ctx context.Context, addr netip.Addr) Server {
	if found, _ := Discover(ctx, addr, time.Second); len(found) > 0 {
		s := found[0]
		s.Addr = addr
		return s
	}
	return Server{Addr: addr}
}

// session runs one control connection.
func (c *Client) session(ctx context.Context, srv Server, port int) error {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "tcp4", netip.AddrPortFrom(srv.Addr, uint16(port)).String())
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	c.mu.Lock()
	c.conn, c.server, c.err, c.search, c.redirect = conn, srv, "", false, netip.Addr{}
	cfg := c.cfg
	c.mu.Unlock()
	ev := c.log.Info()
	if srv.Name != "" {
		ev.Str("server", srv.Name)
	}
	ev.Stringer("addr", srv.Addr).Int("port", port).Msg("connected")
	c.changed()

	if err := c.send("HELO", hello(cfg.MAC, cfg.Name, cfg.MaxRate, c.received.Load())); err != nil {
		return err
	}
	r := bufio.NewReader(conn)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
		op, data, err := readFrame(r)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("connection to %s: %w", srv, err)
		}
		c.handle(op, data)
	}
}

// send writes a frame on the control connection, if there is one.
func (c *Client) send(op string, data []byte) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("not connected")
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	return writeFrame(conn, op, data)
}

// sendStat reports an event with the current counters.
func (c *Client) sendStat(event string, timestamp uint32) {
	st := c.engine.State()
	s := stat{
		Event:          event,
		BytesReceived:  c.received.Load(),
		Jiffies:        uint32(time.Since(c.start).Milliseconds()),
		OutputSize:     st.OutputSize,
		OutputFullness: st.OutputFullness,
		ElapsedMS:      st.ElapsedMS,
		Timestamp:      timestamp,
	}
	_ = c.send("STAT", s.encode())
}

// handle dispatches a server frame.
func (c *Client) handle(op string, data []byte) {
	switch op {
	case "strm":
		s, err := parseStrm(data)
		if err != nil {
			c.log.Warn().Err(err).Msg("bad strm")
			return
		}
		c.handleStrm(s)
	case "audg":
		if g, ok := gain(data); ok {
			c.log.Debug().Uint32("gain", g).Msg("volume")
			c.engine.SetGain(g)
		}
	case "setd":
		// Setting 0 is the player name: an empty request asks for it.
		if len(data) == 1 && data[0] == 0 {
			c.mu.Lock()
			name := c.cfg.Name
			c.mu.Unlock()
			_ = c.send("SETD", append([]byte{0}, name...))
		}
	case "serv":
		if len(data) >= 4 {
			ip := netip.AddrFrom4([4]byte(data[:4]))
			if ip.IsValid() && !ip.IsUnspecified() && ip != netip.AddrFrom4([4]byte{0, 0, 0, 1}) {
				c.log.Info().Stringer("addr", ip).Msg("redirected")
				c.mu.Lock()
				c.redirect = ip
				conn := c.conn
				c.mu.Unlock()
				if conn != nil {
					_ = conn.Close()
				}
			}
		}
	}
}

func (c *Client) handleStrm(s *strm) {
	ev := c.log.Debug().Str("cmd", string(s.Cmd))
	if s.Cmd == 's' {
		ev.Str("format", string(s.Format)).Str("autostart", string(s.Autostart))
	}
	ev.Msg("strm")
	switch s.Cmd {
	case 't':
		c.sendStat("STMt", s.Value)
	case 'q', 'f':
		c.flush()
		c.sendStat("STMf", 0)
	case 'p':
		c.engine.Pause()
		if s.Value > 0 {
			// A timed pause resumes by itself and is not confirmed.
			time.AfterFunc(time.Duration(s.Value)*time.Millisecond, c.engine.Resume)
		} else {
			c.sendStat("STMp", 0)
		}
	case 'u':
		c.engine.Resume()
		c.sendStat("STMr", 0)
	case 's':
		c.startStream(s)
	}
	c.changed()
}

// flush stops every stream and the output.
func (c *Client) flush() {
	c.mu.Lock()
	for _, st := range c.streams {
		st.cancel()
	}
	c.streams = nil
	c.mu.Unlock()
	c.engine.Stop()
}

func (c *Client) startStream(s *strm) {
	c.sendStat("STMc", 0)
	ctx, cancel := context.WithCancel(context.Background())
	st := &stream{cancel: cancel}
	c.mu.Lock()
	c.streams = append(c.streams, st)
	addr := s.Server
	if !addr.Addr().IsValid() || addr.Addr().IsUnspecified() {
		addr = netip.AddrPortFrom(c.server.Addr, s.Server.Port())
	}
	c.mu.Unlock()
	go func() {
		defer cancel()
		err := c.runStream(ctx, st, s, addr)
		c.mu.Lock()
		for i, o := range c.streams {
			if o == st {
				c.streams = append(c.streams[:i], c.streams[i+1:]...)
				break
			}
		}
		c.mu.Unlock()
		if err == nil && ctx.Err() == nil {
			c.log.Debug().Uint64("bytes", st.bytes.Load()).Stringer("addr", addr).Msg("stream done")
		}
		if err != nil && ctx.Err() == nil {
			c.log.Error().Err(err).Msg("stream failed")
			c.mu.Lock()
			c.err = err.Error()
			c.mu.Unlock()
			c.changed()
		}
	}()
}

// runStream fetches one stream and decodes it into a new track.
//
//nolint:funlen // one stream's life in order: connect, headers, decoder, fill, STM reports
func (c *Client) runStream(ctx context.Context, st *stream, s *strm, addr netip.AddrPort) error {
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp4", addr.String())
	if err != nil {
		c.sendStat("STMn", 0)
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	defer func() { _ = c.send("DSCO", []byte{0}) }()
	c.sendStat("STMe", 0)
	if _, err := conn.Write(s.Request); err != nil {
		return err
	}

	br := bufio.NewReaderSize(&countingReader{r: conn, a: &st.bytes, b: &c.received}, 64<<10)
	head, code, err := readHeaders(br)
	if err != nil {
		c.sendStat("STMn", 0)
		return err
	}
	_ = c.send("RESP", head)
	c.sendStat("STMh", 0)
	if code < 200 || code > 299 {
		c.sendStat("STMn", 0)
		return fmt.Errorf("HTTP status %d from %s", code, addr)
	}

	dec, err := decode.New(s.Format, s.PCM, br)
	if err != nil {
		if ctx.Err() == nil {
			c.sendStat("STMn", 0)
		}
		return err
	}
	f := audio.Format{Rate: dec.Rate(), Channels: dec.Channels()}
	t := player.NewTrack(f)
	t.Codec, t.Bits = codecName(s.Format), dec.Bits()
	t.Gain = s.Value // the strm s replay gain field
	c.mu.Lock()
	if ctx.Err() != nil {
		c.mu.Unlock()
		return nil
	}
	c.engine.Add(t)
	c.mu.Unlock()
	c.log.Info().Str("format", string(s.Format)).Int("rate", f.Rate).Int("bits", dec.Bits()).
		Int("channels", f.Channels).Msg("playing")

	// Start once half a second (or what the server asks for) is decoded.
	need := max(f.Rate/2, s.OutThresh*f.Rate/10)
	written, begun := 0, false
	var derr error
	for {
		samples, err := dec.Next()
		if len(samples) > 0 {
			if t.Write(samples) != nil {
				return nil // flushed
			}
			written += len(samples) / f.Channels
		}
		if !begun && (written >= need || err != nil) {
			begun = true
			c.begin(s.Autostart)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				derr = fmt.Errorf("decode: %w", err)
			}
			break
		}
	}
	t.Close()
	if ctx.Err() != nil {
		return nil
	}
	// Fully decoded: the server may send the next track.
	c.sendStat("STMd", 0)
	return derr
}

// codecName names a strm format for display.
func codecName(format byte) string {
	switch format {
	case 'f':
		return "FLAC"
	case 'm':
		return "MP3"
	case 'o':
		return "Vorbis"
	case 'p':
		return "PCM"
	case 'a':
		return "AAC"
	case 'l':
		return "ALAC"
	}
	return string(format)
}

// begin starts the output when the server asked for autostart, or tells the
// server the buffer is ready and waits for its unpause.
func (c *Client) begin(autostart byte) {
	if autostart == '1' || autostart == '3' {
		c.engine.Kick()
		return
	}
	c.sendStat("STMl", 0)
	c.engine.Wake()
}

// events reports what the output does.
func (c *Client) events(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-c.engine.Events:
			switch ev {
			case player.TrackStarted:
				c.log.Debug().Msg("track started")
				c.sendStat("STMs", 0)
			case player.Underrun:
				c.log.Warn().Msg("underrun")
				c.sendStat("STMo", 0)
			case player.Ended:
				c.log.Debug().Msg("ended")
				c.sendStat("STMu", 0)
			}
			c.changed()
		}
	}
}

// heartbeat reports status every second while playing.
func (c *Client) heartbeat(ctx context.Context) {
	t := time.NewTicker(heartbeat)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if c.engine.State().Playing {
				c.sendStat("STMt", 0)
				c.changed()
			}
		}
	}
}

// readHeaders reads the HTTP response head and returns it with the status code.
func readHeaders(br *bufio.Reader) ([]byte, int, error) {
	var head []byte
	for {
		line, err := br.ReadSlice('\n')
		if err != nil {
			return nil, 0, fmt.Errorf("reading HTTP headers: %w", err)
		}
		head = append(head, line...)
		if len(head) > 16<<10 {
			return nil, 0, errors.New("HTTP headers too long")
		}
		if strings.TrimRight(string(line), "\r\n") == "" {
			break
		}
	}
	status, _, _ := strings.Cut(string(head), "\n")
	fields := strings.Fields(status)
	if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
		return nil, 0, fmt.Errorf("bad HTTP status line %q", strings.TrimSpace(status))
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		return nil, 0, fmt.Errorf("bad HTTP status line %q", strings.TrimSpace(status))
	}
	return head, code, nil
}

// countingReader counts the bytes it reads into two counters.
type countingReader struct {
	r    io.Reader
	a, b *atomic.Uint64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.a.Add(uint64(n))
	c.b.Add(uint64(n))
	return n, err
}
