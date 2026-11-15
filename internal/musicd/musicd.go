// Package musicd talks to musicd's REST API (/api/v1) to list the players the
// server knows, such as a WiiM over UPnP, and to drive their sessions: what
// they play, the transport buttons and the volume.
package musicd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tallica/music-client/internal/lms"
)

// Client sends requests to one server.
type Client struct {
	Base string // http://host:port
	HTTP *http.Client
}

// New creates a client for the server at base, such as http://host:port.
func New(base string) *Client {
	return &Client{Base: base, HTTP: &http.Client{Timeout: 5 * time.Second}}
}

// Device is a player the server knows.
type Device struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Driver       string `json:"driver"`
	Model        string `json:"model"`
	Online       bool   `json:"online"`
	Hidden       bool   `json:"hidden"`
	Capabilities struct {
		Volume bool `json:"volume"`
		Seek   bool `json:"seek"`
	} `json:"capabilities"`
}

// Devices lists the players, one entry per physical player.
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var out struct {
		Items []Device `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/devices", nil, &out); err != nil {
		return nil, err
	}
	devs := out.Items[:0]
	for _, d := range out.Items {
		if !d.Hidden {
			devs = append(devs, d)
		}
	}
	return devs, nil
}

type track struct {
	Title      string   `json:"title"`
	Codec      string   `json:"codec"`
	Artist     string   `json:"artist"`
	Album      string   `json:"album"`
	Year       int      `json:"year"`
	Genres     []string `json:"genres"`
	DurationMS int64    `json:"durationMs"`
	SampleRate int      `json:"sampleRate"`
	BitDepth   int      `json:"bitDepth"`
	Bitrate    int      `json:"bitrate"`
	Artwork    *struct {
		ID int64 `json:"id"`
	} `json:"artwork"`
}

type snapshot struct {
	State      string `json:"state"`
	Index      int    `json:"index"`
	PositionMS int64  `json:"positionMs"`
	PositionAt int64  `json:"positionAt"`
	DurationMS int64  `json:"durationMs"`
	Volume     int    `json:"volume"`
	Muted      bool   `json:"muted"`
	Track      *track `json:"track"`
	QueueLen   int    `json:"queueLength"`
	Detached   bool   `json:"detached"`
	External   *struct {
		Track      *track `json:"track"`
		State      string `json:"state"`
		PositionMS int64  `json:"positionMs"`
		PositionAt int64  `json:"positionAt"`
		DurationMS int64  `json:"durationMs"`
	} `json:"external"`
}

// Status is what the device plays, in the form the menu shows for any player.
func (c *Client) Status(ctx context.Context, device string) (*lms.Status, error) {
	var s snapshot
	if err := c.do(ctx, http.MethodGet, "/sessions/"+url.PathEscape(device), nil, &s); err != nil {
		return nil, err
	}
	return s.status(time.Now()), nil
}

func (s *snapshot) status(now time.Time) *lms.Status {
	state, pos, at, dur, t := s.State, s.PositionMS, s.PositionAt, s.DurationMS, s.Track
	// While another app plays on the player, the server reports that instead.
	if s.Detached && s.External != nil {
		e := s.External
		state, pos, at, dur, t = e.State, e.PositionMS, e.PositionAt, e.DurationMS, e.Track
	}
	st := &lms.Status{Mode: mode(state), Volume: s.Volume, Index: s.Index, Tracks: s.QueueLen, Fetched: now}
	if s.Muted {
		st.Volume = -s.Volume
	}
	// The position was sampled at PositionAt; move it on to now while playing.
	st.Time = time.Duration(pos) * time.Millisecond
	if st.Mode == "play" && at > 0 {
		st.Time += now.Sub(time.UnixMilli(at))
	}
	st.Duration = time.Duration(dur) * time.Millisecond
	if t == nil {
		return st
	}
	st.Title, st.Artist, st.Album, st.Year = t.Title, t.Artist, t.Album, t.Year
	if len(t.Genres) > 0 {
		st.Genre = t.Genres[0]
	}
	st.SampleRate, st.SampleSize, st.Codec = t.SampleRate, t.BitDepth, codecName(t.Codec)
	if t.Bitrate > 0 {
		st.Bitrate = strconv.Itoa(t.Bitrate/1000) + "kbps"
	}
	if t.Artwork != nil && t.Artwork.ID != 0 {
		st.CoverID = strconv.FormatInt(t.Artwork.ID, 10)
	}
	if st.Duration == 0 {
		st.Duration = time.Duration(t.DurationMS) * time.Millisecond
	}
	return st
}

// codecName spells a codec the way the menu shows it, such as FLAC or Vorbis.
func codecName(c string) string {
	switch c = strings.ToLower(c); c {
	case "":
		return ""
	case "vorbis", "opus":
		return strings.ToUpper(c[:1]) + c[1:]
	case "pcm", "wav", "aiff":
		return "PCM"
	}
	return strings.ToUpper(c)
}

func mode(state string) string {
	switch state {
	case "playing", "loading":
		return "play"
	case "paused":
		return "pause"
	}
	return "stop"
}

// Play starts or resumes the device's queue.
func (c *Client) Play(ctx context.Context, device string) error {
	return c.post(ctx, device, "/play", map[string]any{})
}

// Pause pauses the device.
func (c *Client) Pause(ctx context.Context, device string) error {
	return c.post(ctx, device, "/pause", nil)
}

// Next skips to the next track.
func (c *Client) Next(ctx context.Context, device string) error {
	return c.post(ctx, device, "/next", nil)
}

// Previous goes back a track, or to the start of this one.
func (c *Client) Previous(ctx context.Context, device string) error {
	return c.post(ctx, device, "/previous", nil)
}

// Seek moves to pos in the current track.
func (c *Client) Seek(ctx context.Context, device string, pos time.Duration) error {
	return c.post(ctx, device, "/seek", map[string]any{"positionMs": pos.Milliseconds()})
}

// SetVolume sets the volume, 0 to 100.
func (c *Client) SetVolume(ctx context.Context, device string, v int) error {
	return c.do(ctx, http.MethodPut, "/sessions/"+url.PathEscape(device)+"/volume", map[string]any{"volume": v}, nil)
}

// SetMute mutes or unmutes the device.
func (c *Client) SetMute(ctx context.Context, device string, on bool) error {
	return c.do(ctx, http.MethodPut, "/sessions/"+url.PathEscape(device)+"/volume", map[string]any{"muted": on}, nil)
}

func (c *Client) post(ctx context.Context, device, action string, body any) error {
	return c.do(ctx, http.MethodPost, "/sessions/"+url.PathEscape(device)+action, body, nil)
}

// do sends a request to path under /api/v1 and decodes the reply into out.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+"/api/v1"+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e) == nil && e.Error.Message != "" {
			return fmt.Errorf("musicd: %s", e.Error.Message)
		}
		return fmt.Errorf("musicd: %s", resp.Status)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("musicd: %w", err)
	}
	return nil
}
