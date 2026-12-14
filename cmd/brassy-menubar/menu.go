package main

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/caseymrm/menuet/v2"
	"github.com/rs/zerolog/log"

	"github.com/brassy/player"
	"github.com/brassy/player/internal/brassy"
	"github.com/brassy/player/internal/lms"
	"github.com/brassy/player/internal/macui"
	"github.com/brassy/player/slim"
)

// Icons are SF Symbols registered under these names, so menu rows and the menu
// bar can use them by name; registerIcons falls back to older system images.
var (
	iconPlay     = "BrassyMenubarPlay"
	iconPause    = "BrassyMenubarPause"
	iconNext     = "BrassyMenubarNext"
	iconPrevious = "BrassyMenubarPrevious"
	iconVolume   = "BrassyMenubarVolume"
	iconMuted    = "BrassyMenubarMuted"
	iconIdle     = "BrassyMenubarIdle"
	iconPlaying  = "BrassyMenubarPlaying"
)

func registerIcons() {
	icons := []struct {
		name     *string
		symbol   string
		points   float64
		fallback string
	}{
		{&iconPlay, "play.fill", 12, "NSTouchBarPlayTemplate"},
		{&iconPause, "pause.fill", 12, "NSTouchBarPauseTemplate"},
		{&iconNext, "forward.fill", 12, "NSTouchBarSkipAheadTemplate"},
		{&iconPrevious, "backward.fill", 12, "NSTouchBarSkipBackTemplate"},
		{&iconVolume, "speaker.wave.2.fill", 12, "NSTouchBarAudioOutputVolumeHighTemplate"},
		{&iconMuted, "speaker.slash.fill", 12, "NSTouchBarAudioOutputVolumeOffTemplate"},
		{&iconIdle, "music.note", 15, ""},
		{&iconPlaying, "waveform", 15, ""},
	}
	for _, ic := range icons {
		if !macui.Symbol(*ic.name, ic.symbol, ic.points, false) {
			log.Warn().
				Str("component", "menu").
				Str("symbol", ic.symbol).
				Str("fallback", ic.fallback).
				Msg("SF Symbol unavailable")
			*ic.name = ic.fallback
		}
	}
}

func (u *ui) menu() []menuet.MenuItem {
	st := u.client.Status()
	u.mu.Lock()
	now, cfg, found := u.now, u.cfg, u.found
	target, devices, devErr := u.target, u.devices, u.devErr
	u.mu.Unlock()

	var items []menuet.MenuItem
	items = append(items, u.nowPlaying(now, st)...)
	items = append(items, menuet.Separator{})
	if u.remote() != nil {
		items = append(items, u.transport(now)...)
		items = append(items, menuet.Separator{})
	}
	items = append(items, connection(st),
		menuet.Regular{Text: "Server", Children: func() []menuet.MenuItem { return u.serverMenu(cfg, found) }},
		menuet.Regular{Runs: []menuet.TextRun{
			{Text: "Control    "},
			{Text: targetName(target, devices), Color: menuet.LabelSecondary},
		}, Children: func() []menuet.MenuItem { return u.controlMenu(target, devices, devErr) }},
		menuet.Regular{Runs: []menuet.TextRun{
			{Text: "Player Name    "},
			{Text: cfg.Name, Color: menuet.LabelSecondary},
		}, Clicked: u.askName},
	)
	return items
}

// nowPlaying is the cover and the track's details. Informational rows are
// static, so they keep full contrast instead of the faded look of disabled
// items.
func (u *ui) nowPlaying(now *lms.Status, st slim.Status) []menuet.MenuItem {
	dev, other := u.targetDevice()
	u.mu.Lock()
	local := u.target == ""
	u.mu.Unlock()
	if !local {
		// What this Mac decodes says nothing about another player.
		st.Output = player.State{}
	}
	var items []menuet.MenuItem
	if cover := u.cover(now); cover != "" {
		items = append(items, menuet.Image{Path: cover, MaxWidth: artSize, MaxHeight: artSize})
	}
	if now == nil || now.Title == "" {
		msg := "Choose something to play on the server"
		switch {
		case !st.Connected:
			msg = "Waiting for a server"
		case other && !dev.Online:
			msg = dev.Name + " is offline"
		}
		return append(items,
			menuet.Regular{Text: "Not Playing", FontSize: 14, FontWeight: menuet.WeightSemibold, Static: true},
			menuet.Regular{Text: msg, FontSize: 12, Color: menuet.LabelSecondary, Static: true},
		)
	}

	items = append(items, menuet.Regular{
		Text: truncate(now.Title, 42), FontSize: 14,
		FontWeight: menuet.WeightSemibold, Static: true,
	})
	if by := byLine(now); by != "" {
		items = append(items, menuet.Regular{Text: by, FontSize: 13, Color: menuet.LabelSecondary, Static: true})
	}
	if now.Duration > 0 {
		pos := now.Position()
		left := now.Duration - pos
		d := now.Duration
		var at func(x float64) (float64, string, string)
		var seek func(x float64)
		// A seek in Ogg starts the stream without its headers, which this
		// Mac's decoder cannot play from. Other players say whether they seek.
		canSeek := st.Output.Codec != "Vorbis"
		if !local {
			canSeek = !other || dev.Capabilities.Seek
		}
		if canSeek {
			at = func(x float64) (float64, string, string) {
				t := time.Duration(x * float64(d)).Truncate(time.Second)
				return float64(t) / float64(d), clock(t), "−" + clock(d-t)
			}
			seek = func(x float64) {
				pos := time.Duration(x * float64(d))
				u.command("seek", func(ctx context.Context, r remote) error { return r.Seek(ctx, pos) })
			}
		}
		if bar, ok := slider(float64(pos)/float64(d), clock(pos), "−"+clock(left), at, seek); ok {
			items = append(items, bar)
		}
	}
	if q := qualityLine(now, st); len(q) > 0 {
		items = append(items, menuet.Regular{Runs: q, FontSize: 11, Static: true})
	}
	return items
}

// slider is a bar filled to frac with left and right under its ends. With
// set, it is a control: while the pointer hovers, and more boldly while it
// drags, the bar shows the spot at gives for it (the knob's place) and the
// labels for that spot. A click or a drop calls set with where it landed.
// at's answers should change in steps, so the bar redraws only then.
func slider(
	frac float64,
	left, right string,
	at func(x float64) (float64, string, string),
	set func(x float64),
) (menuet.Image, bool) {
	dark := macui.Dark()
	png, err := macui.Progress(artSize, frac, -1, false, left, right, dark)
	if err != nil {
		return menuet.Image{}, false
	}
	bar := menuet.Image{Data: png, MaxWidth: artSize}
	if set == nil {
		return bar, true
	}
	bar.ClickedAt = func(x, _ float64) { set(x) }
	// The last picture is handed back rather than nil, so it shows again
	// when the pointer returns to the same spot after the row's own picture
	// came back.
	var last string
	var lastPNG []byte
	picture := func(x float64, drag bool) []byte {
		knob, l, r := at(x)
		key := fmt.Sprint(knob, l, r, drag)
		if key == last {
			return lastPNG
		}
		png, err := macui.Progress(artSize, frac, knob, drag, l, r, dark)
		if err != nil {
			return nil
		}
		last, lastPNG = key, png
		return png
	}
	bar.Hovered = func(x, _ float64) []byte { return picture(x, false) }
	bar.Dragged = func(x, _ float64) []byte { return picture(x, true) }
	return bar, true
}

// cover is the path of the current track's cover, or of the placeholder.
func (u *ui) cover(now *lms.Status) string {
	if now != nil && now.Title != "" {
		if base := u.httpBase(); base != "" {
			key := now.CoverID
			if key == "" {
				key = now.ArtworkURL
			}
			if p := u.art.Cover(base+"|"+key, coverURL(base, now.CoverID, now.ArtworkURL)); p != "" {
				return p
			}
		}
	}
	return u.art.Placeholder()
}

// byLine is "Artist — Album".
func byLine(now *lms.Status) string {
	switch {
	case now.Artist != "" && now.Album != "":
		return truncate(now.Artist+" — "+now.Album, 46)
	case now.Artist != "":
		return truncate(now.Artist, 46)
	}
	return truncate(now.Album, 46)
}

// qualityLine describes the audio quietly: "Hi-Res Lossless" or "Lossless"
// for lossless sources, then the codec and format. What is decoded here wins
// over what the server's library says.
func qualityLine(now *lms.Status, st slim.Status) []menuet.TextRun {
	codec, bits, rate := now.Codec, now.SampleSize, now.SampleRate
	if o := st.Output; o.Format.Rate > 0 && (o.Playing || o.Paused) {
		codec, bits, rate = o.Codec, o.Bits, o.Format.Rate
	}
	lossy := codec == "MP3" || codec == "Vorbis" || codec == "AAC" || codec == "Opus"
	var detail string
	switch {
	case lossy && now.Bitrate != "":
		detail = fmt.Sprintf("%s  %s", codec, now.Bitrate)
	case lossy:
		detail = codec
	case bits > 0 && rate > 0:
		detail = fmt.Sprintf("%s  %d-bit / %s kHz", codec, bits, khz(rate))
	case rate > 0:
		detail = fmt.Sprintf("%s  %s kHz", codec, khz(rate))
	default:
		detail = codec
	}
	var runs []menuet.TextRun
	if !lossy && codec != "" {
		label := "Lossless"
		if bits > 16 || rate > 48000 {
			label = "Hi-Res Lossless"
		}
		runs = append(
			runs,
			menuet.TextRun{Text: label + "   ", Color: menuet.LabelSecondary, FontWeight: menuet.WeightMedium},
		)
	}
	if detail != "" {
		runs = append(runs, menuet.TextRun{Text: detail, Color: menuet.LabelTertiary})
	}
	return runs
}

func (u *ui) transport(now *lms.Status) []menuet.MenuItem {
	mode := ""
	if now != nil {
		mode = now.Mode
	}
	var play menuet.Regular
	switch mode {
	case "play":
		play = menuet.Regular{Text: "Pause", Image: iconPause, Clicked: u.action("pause", remote.Pause)}
	case "pause":
		play = menuet.Regular{Text: "Resume", Image: iconPlay, Clicked: u.action("resume", remote.Resume)}
	default:
		play = menuet.Regular{Text: "Play", Image: iconPlay, Clicked: u.action("play", remote.Play)}
	}
	var volume []menuet.MenuItem
	if now != nil {
		volume = u.volume(now)
	}
	items := make([]menuet.MenuItem, 0, 3+len(volume))
	items = append(items,
		play,
		menuet.Regular{Text: "Next", Image: iconNext, Clicked: u.action("next", remote.Next)},
		menuet.Regular{Text: "Previous", Image: iconPrevious, Clicked: u.action("previous", remote.Previous)},
	)
	return append(items, volume...)
}

// volume is a Mute row and a volume slider. The server reports a muted
// player's volume as negative.
func (u *ui) volume(now *lms.Status) []menuet.MenuItem {
	muted, level := now.Volume < 0, now.Volume
	if muted {
		level = -level
	}
	setMute := func(on bool) func() {
		return func() {
			u.command("mute", func(ctx context.Context, r remote) error { return r.SetMute(ctx, on) })
		}
	}
	mute := menuet.Regular{Text: "Mute", Image: iconVolume, Clicked: setMute(true)}
	right := fmt.Sprintf("%d%%", level)
	if muted {
		mute = menuet.Regular{Text: "Unmute", Image: iconMuted, Clicked: setMute(false)}
		right = "Muted"
	}
	items := []menuet.MenuItem{mute}
	at := func(x float64) (float64, string, string) {
		v := math.Round(x * 100)
		return v / 100, "Volume", fmt.Sprintf("%.0f%%", v)
	}
	set := func(x float64) {
		v := int(math.Round(x * 100))
		u.command("volume", func(ctx context.Context, r remote) error {
			// Setting the volume leaves a muted player muted.
			if muted {
				if err := r.SetMute(ctx, false); err != nil {
					return err
				}
			}
			return r.SetVolume(ctx, v)
		})
	}
	if bar, ok := slider(float64(level)/100, "Volume", right, at, set); ok {
		items = append(items, bar)
	}
	return items
}

// connection is the status line: a small coloured dot and the server's name.
func connection(st slim.Status) menuet.Regular {
	dot := func(c menuet.Color) menuet.TextRun { return menuet.TextRun{Text: "●  ", Color: c, FontSize: 8} }
	var runs []menuet.TextRun
	switch {
	case st.Connected:
		runs = []menuet.TextRun{dot(menuet.SystemGreen), {Text: serverName(st.Server), Color: menuet.LabelSecondary}}
	case st.Searching:
		runs = []menuet.TextRun{dot(menuet.SystemYellow), {Text: "Looking for a server…", Color: menuet.LabelSecondary}}
	default:
		runs = []menuet.TextRun{dot(menuet.SystemRed), {Text: "Not connected", Color: menuet.LabelSecondary}}
	}
	return menuet.Regular{Runs: runs, FontSize: 12, Static: true}
}

func serverName(s slim.Server) string {
	if s.Name != "" {
		return s.Name
	}
	return s.Addr.String()
}

func (u *ui) serverMenu(cfg slim.Config, found []slim.Server) []menuet.MenuItem {
	st := u.client.Status()
	var items []menuet.MenuItem
	if st.Err != "" && !st.Connected {
		items = append(
			items,
			menuet.Regular{Text: truncate(st.Err, 60), FontSize: 12, Color: menuet.LabelSecondary, Static: true},
			menuet.Separator{},
		)
	}
	items = append(
		items,
		menuet.Regular{Text: "Find Automatically", State: cfg.Server == "", Clicked: func() { u.setServer("") }},
	)
	if len(found) > 0 {
		items = append(items, menuet.Separator{})
		for _, s := range found {
			addr := s.Addr.String()
			items = append(items, menuet.Regular{
				Runs: []menuet.TextRun{
					{Text: serverName(s) + "    "},
					{Text: addr, Color: menuet.LabelSecondary},
				},
				State:   cfg.Server == addr,
				Clicked: func() { u.setServer(addr) },
			})
		}
	}
	other := "Other…"
	if cfg.Server != "" && !hasServer(found, cfg.Server) {
		other = "Other: " + cfg.Server + "…"
	}
	return append(
		items,
		menuet.Separator{},
		menuet.Regular{Text: other, State: other != "Other…", Clicked: u.askServer},
	)
}

// action is a menu click that runs a transport action on the controlled
// player.
func (u *ui) action(name string, do func(remote, context.Context) error) func() {
	return func() {
		u.command(name, func(ctx context.Context, r remote) error { return do(r, ctx) })
	}
}

// targetName is the controlled player's name for the Control row.
func targetName(target string, devices []brassy.Device) string {
	if target == "" {
		return "This Mac"
	}
	for _, d := range devices {
		if d.ID == target {
			return truncate(d.Name, 30)
		}
	}
	return truncate(target, 30)
}

// controlMenu picks the player the menu shows and drives: this Mac, or
// another of the server's players, such as a WiiM.
func (u *ui) controlMenu(target string, devices []brassy.Device, devErr string) []menuet.MenuItem {
	items := []menuet.MenuItem{
		menuet.Regular{Text: "This Mac", State: target == "", Clicked: func() { u.setTarget("") }},
	}
	listed := target == ""
	var others []menuet.MenuItem
	for _, d := range devices {
		id := d.ID
		listed = listed || id == target
		runs := []menuet.TextRun{{Text: truncate(d.Name, 36)}}
		if d.Model != "" && d.Model != d.Name {
			runs = append(runs, menuet.TextRun{Text: "    " + truncate(d.Model, 24), Color: menuet.LabelSecondary})
		}
		if !d.Online {
			runs = append(runs, menuet.TextRun{Text: "    Offline", Color: menuet.LabelTertiary})
		}
		others = append(others, menuet.Regular{Runs: runs, State: id == target, Clicked: func() { u.setTarget(id) }})
	}
	if !listed {
		// The saved player is not on this server, or the list is not in yet.
		others = append(others, menuet.Regular{Text: truncate(target, 40), State: true})
	}
	if len(others) > 0 {
		items = append(items, menuet.Separator{})
		items = append(items, others...)
	}
	if devErr != "" {
		items = append(items, menuet.Separator{},
			menuet.Regular{
				Text: "Players unavailable: " + truncate(devErr, 50), FontSize: 12,
				Color: menuet.LabelSecondary, Static: true,
			})
	}
	return items
}
