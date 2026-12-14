// Package lms talks to a server's JSON-RPC interface (slim.request on
// /jsonrpc.js), for what plays and the transport buttons.
package lms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Client sends requests for one player.
type Client struct {
	URL    string // http://host:port/jsonrpc.js
	Player string // the player's MAC address
	HTTP   *http.Client
}

// New creates a client for the server at host:port.
func New(hostport, player string) *Client {
	return &Client{
		URL: "http://" + hostport + "/jsonrpc.js", Player: player,
		HTTP: &http.Client{Timeout: 5 * time.Second},
	}
}

// Request runs a command and returns its result.
func (c *Client) Request(ctx context.Context, args ...string) (map[string]any, error) {
	body, err := json.Marshal(map[string]any{
		"id": 1, "method": "slim.request", "params": []any{c.Player, args},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("lms: %s", resp.Status)
	}
	var out struct {
		Result map[string]any `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("lms: %w", err)
	}
	return out.Result, nil
}

// Status is what the player plays, as the server sees it.
type Status struct {
	Mode     string // play, pause or stop
	Time     time.Duration
	Duration time.Duration
	Volume   int // negative while muted
	Title    string
	Artist   string
	Album    string
	Year     int
	Genre    string
	// CoverID names the track's artwork on the server; ArtworkURL is where to
	// fetch it, absolute or relative to the server.
	CoverID    string
	ArtworkURL string
	SampleRate int    // Hz, from the server's library
	SampleSize int    // bits
	Bitrate    string // such as "320kbps"
	Codec      string // such as "FLAC" or "MP3", when the server says

	Index  int
	Tracks int
	// Fetched is when the status was read, to move Time on while playing.
	Fetched time.Time
}

// Position is the playing position now, moved on from Time while playing.
func (s *Status) Position() time.Duration {
	if s.Mode != "play" {
		return s.Time
	}
	p := s.Time + time.Since(s.Fetched)
	if s.Duration > 0 {
		p = min(p, s.Duration)
	}
	return p
}

// Status asks for the player's status and current track.
func (c *Client) Status(ctx context.Context) (*Status, error) {
	r, err := c.Request(ctx, "status", "-", "1", "tags:acdgilrTyKJ")
	if err != nil {
		return nil, err
	}
	st := &Status{
		Mode:     str(r["mode"]),
		Time:     seconds(r["time"]),
		Duration: seconds(r["duration"]),
		Volume:   int(num(r["mixer volume"])),
		Index:    int(num(r["playlist_cur_index"])),
		Tracks:   int(num(r["playlist_tracks"])),
		Fetched:  time.Now(),
	}
	if loop, ok := r["playlist_loop"].([]any); ok && len(loop) > 0 {
		if t, ok := loop[0].(map[string]any); ok {
			st.Title, st.Artist, st.Album = str(t["title"]), str(t["artist"]), str(t["album"])
			st.Year, st.Genre = int(num(t["year"])), str(t["genre"])
			st.CoverID, st.ArtworkURL = str(t["coverid"]), str(t["artwork_url"])
			st.SampleRate, st.SampleSize = int(num(t["samplerate"])), int(num(t["samplesize"]))
			st.Bitrate = str(t["bitrate"])
			if st.Duration == 0 {
				st.Duration = seconds(t["duration"])
			}
		}
	}
	return st, nil
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// num reads a number that servers send either as a number or a string.
func num(v any) float64 {
	switch v := v.(type) {
	case float64:
		return v
	case string:
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	return 0
}

func seconds(v any) time.Duration {
	return time.Duration(num(v) * float64(time.Second))
}
