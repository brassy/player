// Command brassy-menubar is a macOS menu bar player for Slimproto (Squeezebox
// protocol) servers such as brassyd: the server streams to it like to any
// squeezelite player, and the menu shows what plays and drives the server's
// queue.
package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	stdlog "log"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/caseymrm/menuet/v2"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/brassy/player/internal/brassy"
	"github.com/brassy/player/internal/lms"
	"github.com/brassy/player/internal/version"
	"github.com/brassy/player/slim"
)

const appName = "Brassy Menubar"

// Preference keys.
const (
	prefServer = "server"
	prefName   = "name"
	prefMAC    = "mac"
	prefTarget = "target" // the device id of the player to control; empty for this Mac
)

func main() {
	server := flag.String("server", "", "server host[:port] (default: the saved one, or discovery)")
	name := flag.String("name", "", "player name (default: the saved one, or the computer name)")
	debug := flag.Bool("debug", false, "log at debug level (not saved)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String())
		return
	}

	logger := newLogger(*debug)
	log.Logger = logger
	stdlog.SetFlags(0)
	stdlog.SetOutput(stdlogWriter{logger.With().Str("component", "menuet").Logger()})

	prefs := menuet.Defaults()
	if *server != "" {
		prefs.SetString(prefServer, *server)
	}
	if *name != "" {
		prefs.SetString(prefName, *name)
	}
	cfg := slim.Config{
		Server: prefs.String(prefServer),
		Name:   prefs.String(prefName),
		MAC:    playerMAC(prefs),
		Log:    &logger,
	}
	if cfg.Name == "" {
		cfg.Name = defaultName()
	}

	u := &ui{client: slim.New(cfg), cfg: cfg, target: prefs.String(prefTarget)}
	u.client.OnChange = u.refresh
	u.art = newArtCache(u.refresh)

	app := menuet.App()
	app.Name = appName
	app.Label = "io.github.brassy.menubar"
	app.Children = u.menu
	app.HideStartup()
	registerIcons()

	ctx := context.Background()
	go u.client.Run(ctx)
	go u.poll(ctx)
	go u.discover(ctx)
	u.refresh()
	app.RunApplication()
}

// newLogger returns the console logger on stderr, colouring only on a
// terminal.
func newLogger(debug bool) zerolog.Logger {
	level := zerolog.InfoLevel
	if debug {
		level = zerolog.DebugLevel
	}
	noColor := true
	if fi, err := os.Stderr.Stat(); err == nil {
		noColor = fi.Mode()&os.ModeCharDevice == 0
	}
	w := zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: "15:04:05.000", NoColor: noColor}
	return zerolog.New(w).Level(level).With().Timestamp().Logger()
}

// stdlogWriter sends the standard log package's lines (menuet's) to zerolog
// at warn level.
type stdlogWriter struct{ l zerolog.Logger }

func (w stdlogWriter) Write(p []byte) (int, error) {
	w.l.Warn().Msg(strings.TrimRight(string(p), "\r\n"))
	return len(p), nil
}

// playerMAC returns the saved player id, creating a random, locally
// administered one the first time.
func playerMAC(prefs *menuet.UserDefaults) net.HardwareAddr {
	if mac, err := net.ParseMAC(prefs.String(prefMAC)); err == nil && len(mac) == 6 {
		return mac
	}
	mac := make(net.HardwareAddr, 6)
	_, _ = rand.Read(mac)
	mac[0] = mac[0]&^0x01 | 0x02 // unicast, locally administered
	prefs.SetString(prefMAC, mac.String())
	return mac
}

func defaultName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return appName
	}
	return strings.TrimSuffix(h, ".local")
}

// ui is the menu bar state.
type ui struct {
	client *slim.Client
	art    *artCache

	mu    sync.Mutex
	cfg   slim.Config
	now   *lms.Status // what the server says plays; nil if unknown
	found []slim.Server
	// target is the device id of the player the menu controls, or "" for this
	// Mac. devices are the server's other players, listed when devicesAt.
	target    string
	devices   []brassy.Device
	devicesAt time.Time
	devErr    string
}

// remote returns the player the menu controls on the connected server, or nil.
func (u *ui) remote() remote {
	base := u.httpBase()
	if base == "" {
		return nil
	}
	u.mu.Lock()
	target := u.target
	u.mu.Unlock()
	if target == "" {
		return rpcRemote{lms.New(strings.TrimPrefix(base, "http://"), u.client.MAC())}
	}
	return restRemote{brassy.New(base), target}
}

// selfID is this Mac's device id on brassyd.
func (u *ui) selfID() string { return "slimproto:" + u.client.MAC() }

// targetDevice is the controlled player as the server lists it, if it is
// another player and listed.
func (u *ui) targetDevice() (brassy.Device, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, d := range u.devices {
		if u.target != "" && d.ID == u.target {
			return d, true
		}
	}
	return brassy.Device{}, false
}

// setTarget makes the menu control the player with this device id, or this
// Mac for "".
func (u *ui) setTarget(id string) {
	menuet.Defaults().SetString(prefTarget, id)
	u.mu.Lock()
	u.target, u.now = id, nil
	u.mu.Unlock()
	u.refresh()
	go u.update(context.Background())
}

// httpBase is the connected server's HTTP address, or "" when unknown.
func (u *ui) httpBase() string {
	st := u.client.Status()
	if !st.Connected || st.Server.JSONPort == 0 {
		return ""
	}
	return "http://" + netip.AddrPortFrom(st.Server.Addr, uint16(st.Server.JSONPort)).String()
}

// poll keeps the track info current.
func (u *ui) poll(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		u.update(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (u *ui) update(ctx context.Context) {
	u.listDevices(ctx)
	c := u.remote()
	var st *lms.Status
	if c != nil {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		var err error
		if st, err = c.Status(cctx); err != nil {
			log.Warn().Str("component", "app").Err(err).Msg("status failed")
		}
		cancel()
	}
	u.mu.Lock()
	u.now = st
	u.mu.Unlock()
	u.refresh()
}

// listDevices refreshes the server's players for the Control menu, at most
// every 15 seconds.
func (u *ui) listDevices(ctx context.Context) {
	base := u.httpBase()
	u.mu.Lock()
	fresh := time.Since(u.devicesAt) < 15*time.Second
	u.mu.Unlock()
	if base == "" || fresh {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	devs, err := brassy.New(base).Devices(cctx)
	cancel()
	self := u.selfID()
	var others []brassy.Device
	for _, d := range devs {
		if d.ID != self {
			others = append(others, d)
		}
	}
	u.mu.Lock()
	u.devices, u.devicesAt, u.devErr = others, time.Now(), ""
	if err != nil {
		u.devErr = err.Error()
	}
	u.mu.Unlock()
}

// command runs an action on the controlled player and refreshes the track
// info.
func (u *ui) command(name string, do func(ctx context.Context, r remote) error) {
	r := u.remote()
	if r == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := do(ctx, r); err != nil {
		log.Error().Str("component", "app").Str("command", name).Err(err).Msg("command failed")
	}
	time.Sleep(300 * time.Millisecond)
	u.update(context.Background())
}

// discover keeps a list of the servers on the network for the Server menu.
func (u *ui) discover(ctx context.Context) {
	for {
		found, _ := slim.Discover(ctx, netip.Addr{}, 2*time.Second)
		u.mu.Lock()
		u.found = found
		u.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// refresh updates the menu bar title and any open menu.
func (u *ui) refresh() {
	st := u.client.Status()
	u.mu.Lock()
	now, local := u.now, u.target == ""
	u.mu.Unlock()
	// The menu bar shows only whether something plays; the track is in the menu.
	state := &menuet.MenuState{Image: iconIdle}
	if (local && st.Output.Playing) || (now != nil && now.Mode == "play") {
		state.Image = iconPlaying
	}
	if state.Image == "" { // no SF Symbols
		state.Title = "♪"
	}
	menuet.App().SetMenuState(state)
	menuet.App().MenuChanged()
}

func hasServer(found []slim.Server, addr string) bool {
	for _, s := range found {
		if s.Addr.String() == addr {
			return true
		}
	}
	return false
}

func (u *ui) setServer(addr string) {
	menuet.Defaults().SetString(prefServer, addr)
	u.mu.Lock()
	u.cfg.Server = addr
	cfg := u.cfg
	u.now, u.devices, u.devicesAt = nil, nil, time.Time{}
	u.mu.Unlock()
	u.client.SetConfig(cfg)
	u.refresh()
}

func (u *ui) askServer() {
	u.mu.Lock()
	cur := u.cfg.Server
	u.mu.Unlock()
	r := menuet.App().Alert(menuet.Alert{
		MessageText:     "Connect to Server",
		InformativeText: "Enter the server's address, optionally with the Slimproto port (default 3483).",
		Buttons:         []string{"Connect", "Cancel"},
		Inputs:          []menuet.AlertInput{{Placeholder: "192.168.1.10", Value: cur}},
	})
	if r.Button != 0 || len(r.Inputs) == 0 {
		return
	}
	u.setServer(strings.TrimSpace(r.Inputs[0]))
}

func (u *ui) askName() {
	u.mu.Lock()
	cur := u.cfg.Name
	u.mu.Unlock()
	r := menuet.App().Alert(menuet.Alert{
		MessageText:     "Player Name",
		InformativeText: "The name servers show for this player. Changing it reconnects.",
		Buttons:         []string{"Save", "Cancel"},
		Inputs:          []menuet.AlertInput{{Placeholder: defaultName(), Value: cur}},
	})
	if r.Button != 0 || len(r.Inputs) == 0 {
		return
	}
	name := strings.TrimSpace(r.Inputs[0])
	menuet.Defaults().SetString(prefName, name)
	if name == "" {
		name = defaultName()
	}
	u.mu.Lock()
	u.cfg.Name = name
	cfg := u.cfg
	u.mu.Unlock()
	u.client.SetConfig(cfg)
	u.refresh()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func clock(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func khz(rate int) string {
	return strings.TrimSuffix(strconv.FormatFloat(float64(rate)/1000, 'f', 1, 64), ".0")
}
