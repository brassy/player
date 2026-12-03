package slim

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// Server is a server found by discovery, or configured by hand.
type Server struct {
	Name     string
	Addr     netip.Addr
	JSONPort int // HTTP port of the JSON-RPC interface; 0 if unknown
	Version  string
}

func (s Server) String() string {
	if s.Name != "" {
		return s.Name + " (" + s.Addr.String() + ")"
	}
	return s.Addr.String()
}

// discoveryRequest asks for the server's name, address, HTTP port and version.
var discoveryRequest = []byte("eNAME\x00IPAD\x00JSON\x00VERS\x00")

// Discover broadcasts a discovery request and collects the replies that come
// within wait. When to is valid, the request goes to that address only.
func Discover(ctx context.Context, to netip.Addr, wait time.Duration) ([]Server, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
		})
		return errors.Join(err, serr)
	}}
	pc, err := lc.ListenPacket(ctx, "udp4", ":0")
	if err != nil {
		return nil, err
	}
	defer pc.Close()
	targets := []netip.Addr{to}
	if !to.IsValid() {
		targets = broadcastAddrs()
	}
	for _, t := range targets {
		_, _ = pc.WriteTo(discoveryRequest, net.UDPAddrFromAddrPort(netip.AddrPortFrom(t, Port)))
	}
	deadline := time.Now().Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = pc.SetReadDeadline(deadline)
	var out []Server
	buf := make([]byte, 1500)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			break
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		s, ok := parseDiscovery(buf[:n], ua.AddrPort().Addr().Unmap())
		if !ok || slices.ContainsFunc(out, func(o Server) bool { return o.Addr == s.Addr }) {
			continue
		}
		out = append(out, s)
	}
	return out, ctx.Err()
}

// parseDiscovery decodes a reply: "E" and tag (4 bytes), length (1), value.
func parseDiscovery(b []byte, from netip.Addr) (Server, bool) {
	if len(b) == 0 || b[0] != 'E' {
		return Server{}, false
	}
	s := Server{Addr: from}
	b = b[1:]
	for len(b) >= 5 {
		n := int(b[4])
		if len(b) < 5+n {
			break
		}
		v := string(b[5 : 5+n])
		switch string(b[:4]) {
		case "NAME":
			s.Name = v
		case "IPAD":
			if a, err := netip.ParseAddr(v); err == nil && !a.IsUnspecified() {
				s.Addr = a
			}
		case "JSON":
			s.JSONPort, _ = strconv.Atoi(v)
		case "VERS":
			s.Version = v
		}
		b = b[5+n:]
	}
	return s, true
}

// broadcastAddrs lists the limited broadcast address and the directed one of
// every IPv4 interface, since macOS sends the limited one out of one interface.
func broadcastAddrs() []netip.Addr {
	out := []netip.Addr{netip.AddrFrom4([4]byte{255, 255, 255, 255})}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagBroadcast == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			ip, mask := ipn.IP.To4(), ipn.Mask
			if len(mask) == 16 {
				mask = mask[12:]
			}
			var b [4]byte
			for i := range b {
				b[i] = ip[i] | ^mask[i]
			}
			out = append(out, netip.AddrFrom4(b))
		}
	}
	return out
}
