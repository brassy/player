package main

import (
	"context"
	"strconv"
	"time"

	"github.com/tallica/music-client/internal/lms"
	"github.com/tallica/music-client/internal/musicd"
)

// remote is the player the menu shows and drives: this Mac through the
// server's JSON-RPC interface, or another of the server's players, such as a
// WiiM, through musicd's REST API.
type remote interface {
	Status(ctx context.Context) (*lms.Status, error)
	Play(ctx context.Context) error
	Pause(ctx context.Context) error
	Resume(ctx context.Context) error
	Next(ctx context.Context) error
	Previous(ctx context.Context) error
	Seek(ctx context.Context, pos time.Duration) error
	SetVolume(ctx context.Context, v int) error
	SetMute(ctx context.Context, on bool) error
}

// rpcRemote drives this Mac's player over JSON-RPC.
type rpcRemote struct{ c *lms.Client }

func (r rpcRemote) Status(ctx context.Context) (*lms.Status, error) { return r.c.Status(ctx) }
func (r rpcRemote) Play(ctx context.Context) error                  { return r.req(ctx, "play") }
func (r rpcRemote) Pause(ctx context.Context) error                 { return r.req(ctx, "pause", "1") }
func (r rpcRemote) Resume(ctx context.Context) error                { return r.req(ctx, "pause", "0") }
func (r rpcRemote) Next(ctx context.Context) error                  { return r.req(ctx, "button", "fwd") }
func (r rpcRemote) Previous(ctx context.Context) error              { return r.req(ctx, "button", "rew") }

func (r rpcRemote) Seek(ctx context.Context, pos time.Duration) error {
	return r.req(ctx, "time", strconv.FormatFloat(pos.Seconds(), 'f', 1, 64))
}

func (r rpcRemote) SetVolume(ctx context.Context, v int) error {
	return r.req(ctx, "mixer", "volume", strconv.Itoa(v))
}

func (r rpcRemote) SetMute(ctx context.Context, on bool) error {
	if on {
		return r.req(ctx, "mixer", "muting", "1")
	}
	return r.req(ctx, "mixer", "muting", "0")
}

func (r rpcRemote) req(ctx context.Context, args ...string) error {
	_, err := r.c.Request(ctx, args...)
	return err
}

// restRemote drives another of musicd's players.
type restRemote struct {
	c  *musicd.Client
	id string
}

func (r restRemote) Status(ctx context.Context) (*lms.Status, error) { return r.c.Status(ctx, r.id) }
func (r restRemote) Play(ctx context.Context) error                  { return r.c.Play(ctx, r.id) }
func (r restRemote) Pause(ctx context.Context) error                 { return r.c.Pause(ctx, r.id) }
func (r restRemote) Resume(ctx context.Context) error                { return r.c.Play(ctx, r.id) }
func (r restRemote) Next(ctx context.Context) error                  { return r.c.Next(ctx, r.id) }
func (r restRemote) Previous(ctx context.Context) error              { return r.c.Previous(ctx, r.id) }

func (r restRemote) Seek(ctx context.Context, pos time.Duration) error {
	return r.c.Seek(ctx, r.id, pos)
}

func (r restRemote) SetVolume(ctx context.Context, v int) error { return r.c.SetVolume(ctx, r.id, v) }
func (r restRemote) SetMute(ctx context.Context, on bool) error { return r.c.SetMute(ctx, r.id, on) }
