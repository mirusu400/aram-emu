//go:build windows || darwin || linux

package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

func TestReferenceBREWRankings(t *testing.T) {
	type screen struct {
		keys     string
		commands []byte
		region   image.Rectangle
		hash     string
	}
	tests := []struct {
		service, variable string
		screens           []screen
	}{
		{protocol.KartRanking, "ARAM_KART_RACING_PACKAGE", []screen{
			// Complete a rookie license attempt and return to Ranking Update.
			{"250 ok 25 ok 50 ok 35 ok 450 5200 num2 55 ok 40 back 40 back 75 down ok 90 ok 50",
				[]byte{1, 4}, image.Rect(10, 62, 111, 89), "73582ca00e794865aa9fe624a4fff14bbad8b63a54a87707e6a581e31cbaa97f"}, // 5 RP, rank 1.
		}},
		{protocol.KafraRanking, "ARAM_KAFRA_QUEST_PACKAGE", []screen{
			// Accept the first quest, enter the dungeon and end the adventure.
			// Confirm submission, then inspect the first standings row.
			{"350 ok 100 ok 45 down ok 60 ok 60 ok 60 ok 60 ok 60 ok 60 down ok 65 " +
				"ok 45 ok 45 ok 45 ok 45 ok 45 ok 45 ok 45 ok 45 ok 45 ok 45 back 50 ok 45 ok 120",
				[]byte{255, 1, 2}, image.Rect(30, 55, 145, 93), "a8e4a445b5d3e9bd27c7c09f0a77e0aca7a362be8b0e88f25ca8927987776087"},
			// Return to the title and recheck the same handset's personal rank.
			{"ok 60 back 60 ok 65 ok 65", []byte{255, 0}, image.Rect(39, 93, 139, 123), "228147abd07ae4c3af87634ce273717fa7c77e572537868a4b0adf713ecbf9f2"},
		}},
		{protocol.ThiefRanking, "ARAM_RAGNAROK_THIEF_PACKAGE", []screen{
			{"360 ok 30 down down down down ok 40 num1 120", []byte{'a'}, image.Rect(48, 102, 127, 140), "09be15a2a25e180c4d9b3d51bc4a225a1566c10d6ed81e470d47d41dd3890957"},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.service, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			t.Setenv("ARAM_NETWORK_NUMBER", "01012341234")
			catalog := httptest.NewServer(http.NotFoundHandler())
			t.Cleanup(catalog.Close)
			h := NewNativeHandset()
			t.Cleanup(func() { h.Close(); h.CloseNetwork() })
			h.cheatStore.baseURL = catalog.URL
			if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			f := h.factory.(application.Factory)
			exchange := f.SocketExchange
			var commands []byte
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == tc.service && len(frame) != 0 {
					commands = append(commands, frame[0])
				}
				return reply, err
			}
			h.factory = f
			ctx := context.Background()
			if _, err := h.Open(ctx, frontend.OpenRequest{Path: path}); err != nil {
				t.Fatal(err)
			}
			if err := h.Execute(ctx, frontend.CommandStart); err != nil {
				t.Fatal(err)
			}
			for _, screen := range tc.screens {
				playHandsetKeys(t, h, screen.keys)
				if !bytes.Equal(commands, screen.commands) {
					t.Fatalf("commands %x, want %x", commands, screen.commands)
				}
				commands = nil
				frame := h.VideoFrame().Image
				if frame == nil || !screen.region.In(frame.Bounds()) {
					t.Fatalf("missing screen region %v", screen.region)
				}
				pixels := image.NewRGBA(image.Rect(0, 0, screen.region.Dx(), screen.region.Dy()))
				draw.Draw(pixels, pixels.Bounds(), frame, screen.region.Min, draw.Src)
				if got := fmt.Sprintf("%x", sha256.Sum256(pixels.Pix)); got != screen.hash {
					t.Fatalf("screen %v digest %s, want %s", screen.region, got, screen.hash)
				}
			}
		})
	}
}
