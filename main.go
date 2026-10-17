// Command music-client is a macOS menu bar player for Slimproto (Squeezebox
// protocol) servers such as musicd: the server streams to it like to any
// squeezelite player, and the menu shows what plays and drives the server's
// queue.
package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/caseymrm/menuet/v2"

	"github.com/tallica/music-client/internal/lms"
	"github.com/tallica/music-client/internal/slim"
)

const appName = "Music Client"

// Preference keys.
const (
	prefServer = "server"
	prefName   = "name"
	prefMAC    = "mac"
)

func main() {
	server := flag.String("server", "", "server host[:port] (default: the saved one, or discovery)")
	name := flag.String("name", "", "player name (default: the saved one, or the computer name)")
	flag.Parse()

	prefs := menuet.Defaults()
	if *server != "" {
		prefs.SetString(prefServer, *server)
	}
	if *name != "" {
		prefs.SetString(prefName, *name)
	}
	cfg := slim.Config{Server: prefs.String(prefServer), Name: prefs.String(prefName), MAC: playerMAC(prefs)}
	if cfg.Name == "" {
		cfg.Name = defaultName()
	}

	u := &ui{client: slim.New(cfg), cfg: cfg}
	u.client.OnChange = u.refresh
	u.art = newArtCache(u.refresh)

	app := menuet.App()
	app.Name = appName
	app.Label = "com.github.tallica.music-client"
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
}

// rpc returns a JSON-RPC client for the connected server, or nil.
func (u *ui) rpc() *lms.Client {
	base := u.httpBase()
	if base == "" {
		return nil
	}
	return lms.New(strings.TrimPrefix(base, "http://"), u.client.MAC())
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
	c := u.rpc()
	var st *lms.Status
	if c != nil {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		var err error
		if st, err = c.Status(cctx); err != nil {
			log.Printf("status: %v", err)
		}
		cancel()
	}
	u.mu.Lock()
	u.now = st
	u.mu.Unlock()
	u.refresh()
}

// command sends a request to the server and refreshes the track info.
func (u *ui) command(args ...string) {
	c := u.rpc()
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Request(ctx, args...); err != nil {
		log.Printf("%s: %v", strings.Join(args, " "), err)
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
	now := u.now
	u.mu.Unlock()
	// The menu bar shows only whether something plays; the track is in the menu.
	state := &menuet.MenuState{Image: iconIdle}
	if st.Output.Playing || (now != nil && now.Mode == "play") {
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
	u.now = nil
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
