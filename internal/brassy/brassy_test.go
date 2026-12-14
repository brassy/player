package brassy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClient(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.EscapedPath()+" "+string(body))
		switch r.URL.Path {
		case "/api/v1/devices":
			_, _ = io.WriteString(w, `{"items":[
				{"id":"uuid:a","name":"Living Room","driver":"upnp","model":"WiiM Pro Plus","online":true,"capabilities":{"seek":true,"volume":true}},
				{"id":"slimproto:aa:bb:cc:dd:ee:ff","name":"Living Room","driver":"slimproto","hidden":true}]}`)
		case "/api/v1/sessions/uuid:a":
			at := time.Now().Add(-2 * time.Second).UnixMilli()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"state": "playing", "index": 2, "positionMs": 10000, "positionAt": at, "durationMs": 200000,
				"volume": 40, "muted": true, "queueLength": 9,
				"track": map[string]any{
					"title": "Song", "artist": "Band", "album": "Record", "codec": "flac",
					"sampleRate": 96000, "bitDepth": 24, "genres": []string{"Jazz"}, "artwork": map[string]any{"id": 7},
				},
			})
		case "/api/v1/sessions/uuid:b/next":
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":{"code":"offline","message":"device is offline"}}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()
	c, ctx := New(srv.URL), context.Background()

	devs, err := c.Devices(ctx)
	if err != nil || len(devs) != 1 || devs[0].Model != "WiiM Pro Plus" || !devs[0].Capabilities.Seek {
		t.Fatalf("devices: %+v, %v", devs, err)
	}

	st, err := c.Status(ctx, "uuid:a")
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode != "play" || st.Volume != -40 || st.Title != "Song" || st.Codec != "FLAC" || st.CoverID != "7" ||
		st.SampleRate != 96000 || st.SampleSize != 24 || st.Genre != "Jazz" || st.Index != 2 || st.Tracks != 9 {
		t.Errorf("status: %+v", st)
	}
	// The position is moved on from when the server sampled it.
	if st.Time < 11*time.Second || st.Time > 14*time.Second {
		t.Errorf("time %v, want about 12s", st.Time)
	}

	got = nil
	_ = c.Seek(ctx, "uuid:a", 90*time.Second)
	_ = c.SetVolume(ctx, "uuid:a", 55)
	_ = c.SetMute(ctx, "uuid:a", false)
	_ = c.Play(ctx, "uuid:a")
	want := []string{
		`POST /api/v1/sessions/uuid:a/seek {"positionMs":90000}`,
		`PUT /api/v1/sessions/uuid:a/volume {"volume":55}`,
		`PUT /api/v1/sessions/uuid:a/volume {"muted":false}`,
		`POST /api/v1/sessions/uuid:a/play {}`,
	}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Errorf("request %d: %q, want %q", i, got, want[i])
			break
		}
	}

	if err := c.Next(ctx, "uuid:b"); err == nil || err.Error() != "brassy: device is offline" {
		t.Errorf("error: %v", err)
	}
}
