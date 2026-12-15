// Package slim is a Slimproto (Squeezebox protocol) player client: it finds a
// server, keeps the control connection open, fetches the streams the server
// asks for and reports what the output does.
//
// The wire formats come from the public SlimProto protocol documentation and
// from brassyd's own server implementation; no GPL player code was consulted.
package slim

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"

	"github.com/brassy/player/decode"
)

// Port is the Slimproto discovery (UDP) and control (TCP) port.
const Port = 3483

// writeFrame encodes a client frame: the opcode, a 4-byte big-endian length and
// the data.
func writeFrame(w io.Writer, op string, data []byte) error {
	b := make([]byte, 8, 8+len(data))
	copy(b, op)
	binary.BigEndian.PutUint32(b[4:], uint32(len(data)))
	_, err := w.Write(append(b, data...))
	return err
}

// readFrame reads a server frame: a 2-byte length of what follows, the opcode
// and the data.
func readFrame(r io.Reader) (op string, data []byte, err error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", nil, err
	}
	n := int(binary.BigEndian.Uint16(head[:]))
	if n < 4 {
		return "", nil, fmt.Errorf("slim: frame of %d bytes", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", nil, err
	}
	return string(b[:4]), b[4:], nil
}

// deviceID is the HELO device type; 12 is what software players use.
const deviceID = 12

// hello builds a HELO body: device ID, revision, MAC, UUID, WLAN channels,
// bytes received and language (36 bytes), then the capabilities.
func hello(mac net.HardwareAddr, name string, maxRate int, received uint64) []byte {
	caps := make([]string, 0, 5+len(decode.Codecs))
	caps = append(caps,
		"Model=squeezelite",
		"ModelName="+strings.NewReplacer(",", " ", "=", " ").Replace(name),
		"AccuratePlayPoints=0",
		"HasDigitalOut=0",
		fmt.Sprintf("MaxSampleRate=%d", maxRate),
	)
	caps = append(caps, decode.Codecs...)
	c := strings.Join(caps, ",")

	b := make([]byte, 36, 36+len(c))
	b[0] = deviceID
	b[1] = 0
	copy(b[2:8], mac)
	// UUID (8..24) stays zero; players are identified by MAC.
	binary.BigEndian.PutUint16(b[24:26], 0x07ff)
	binary.BigEndian.PutUint64(b[26:34], received)
	return append(b, c...)
}

// stat is a STAT report.
type stat struct {
	Event          string
	BufferSize     uint32
	BufferFullness uint32
	BytesReceived  uint64
	Jiffies        uint32
	OutputSize     uint32
	OutputFullness uint32
	ElapsedMS      uint32
	Timestamp      uint32 // echoed from strm t
}

// encode lays a STAT out in its 53 bytes.
func (s stat) encode() []byte {
	b := make([]byte, 53)
	be := binary.BigEndian
	copy(b[0:4], s.Event)
	// 4: CRLFs in the buffer, 5-6: MAS state; unused.
	be.PutUint32(b[7:11], s.BufferSize)
	be.PutUint32(b[11:15], s.BufferFullness)
	be.PutUint64(b[15:23], s.BytesReceived)
	be.PutUint16(b[23:25], 0xffff) // signal strength: wired
	be.PutUint32(b[25:29], s.Jiffies)
	be.PutUint32(b[29:33], s.OutputSize)
	be.PutUint32(b[33:37], s.OutputFullness)
	be.PutUint32(b[37:41], s.ElapsedMS/1000)
	// 41-43: voltage; unused.
	be.PutUint32(b[43:47], s.ElapsedMS)
	be.PutUint32(b[47:51], s.Timestamp)
	// 51-53: error code; none.
	return b
}

// strm is a parsed strm command.
type strm struct {
	Cmd       byte
	Autostart byte
	Format    byte
	PCM       decode.PCMParams
	Threshold int            // KB of input before starting
	OutThresh int            // tenths of a second of output before starting
	Value     uint32         // t: timestamp, p/u: delay in ms, s: replay gain (16.16, 0 is none)
	Server    netip.AddrPort // zero address: the control server
	Request   []byte         // the HTTP request to send, for 's'
}

func parseStrm(d []byte) (*strm, error) {
	if len(d) < 24 {
		return nil, fmt.Errorf("slim: strm of %d bytes", len(d))
	}
	s := &strm{
		Cmd: d[0], Autostart: d[1], Format: d[2],
		Threshold: int(d[7]), OutThresh: int(d[12]),
		Value:   binary.BigEndian.Uint32(d[14:18]),
		Request: d[24:],
	}
	if s.Format == 'p' {
		s.PCM = pcmParams(d[3], d[4], d[5], d[6])
	}
	ip := netip.AddrFrom4([4]byte(d[20:24]))
	s.Server = netip.AddrPortFrom(ip, binary.BigEndian.Uint16(d[18:20]))
	return s, nil
}

// pcmRates are the strm sample rate codes; the ones past '9' are the high rates
// current servers send.
var pcmRates = map[byte]int{
	'0': 11025, '1': 22050, '2': 32000, '3': 44100, '4': 48000,
	'5': 8000, '6': 12000, '7': 16000, '8': 24000, '9': 96000,
	':': 88200, ';': 176400, '<': 192000, '=': 352800, '>': 384000,
}

// pcmParams decodes the strm PCM fields; '?' leaves a field to the stream.
func pcmParams(size, rate, ch, endian byte) decode.PCMParams {
	var p decode.PCMParams
	switch size {
	case '0':
		p.Bits = 8
	case '1':
		p.Bits = 16
	case '2':
		p.Bits = 24
	case '3':
		p.Bits = 32
	}
	p.Rate = pcmRates[rate]
	switch ch {
	case '1':
		p.Channels = 1
	case '2':
		p.Channels = 2
	}
	switch endian {
	case '0':
		p.Endian, p.BigEndian = true, true
	case '1':
		p.Endian = true
	}
	return p
}

// gain reads the volume from an audg body as a 16.16 fixed-point factor.
func gain(d []byte) (uint32, bool) {
	be := binary.BigEndian
	switch {
	case len(d) >= 18:
		return be.Uint32(d[10:14]), true
	case len(d) >= 8:
		// Old-style levels, 0 to 128.
		return be.Uint32(d[0:4]) * 65536 / 128, true
	}
	return 0, false
}
