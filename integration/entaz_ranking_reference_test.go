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

// Entaz KTF titles reach their virtual ranking servers through the ordinary
// handset network. Each screen records the first byte of every request sent
// to the title's service and hashes the region that shows the reply.
func TestReferenceEntazRankings(t *testing.T) {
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
		{protocol.SagakRanking, "ARAM_SAGAK_PACKAGE", []screen{
			// Open RANK, choose the online ranking and accept the call notice.
			{"300 ok 60 down 30 ok 100 ok 100 ok 100", []byte{1, 4},
				image.Rect(4, 36, 116, 112), "34a24c9c5f2037cf781e0e75b8a6ab2f059a681b0720b4c2cd6518ade5ee60c1"}, // Rule 1: rank 1 with an empty record.
			// Step to the fourth rule, whose saved record has 120 points.
			{"right 100 right 100 right 100", []byte{4, 4, 4},
				image.Rect(4, 36, 116, 112), "86b7e49b43c5386bd27ec660c5104564da4d67bad4f2edee7eb05defa8edde88"},
		}},
		{protocol.SchoolHazardRanking, "ARAM_SCHOOL_HAZARD_PACKAGE", []screen{
			// Register the saved 19300-point score from the title menu.
			{"300 ok 60 down 20 down 20 down 20 ok 100 hash 200", []byte{1},
				image.Rect(30, 95, 140, 140), "6c1950ee5e7bce9216848808c128b0b5908bdb1380e49c3146004aed0b226979"}, // Rank 1, score 19300.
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
