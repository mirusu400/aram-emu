//go:build windows || darwin || linux

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// ZIO Interactive titles reach their virtual game server through the ordinary
// handset network. Each case records the command of every request sent to the
// title's service and hashes the region that shows the server's answer.
func TestReferenceZioServices(t *testing.T) {
	tests := []struct {
		name, service, variable string
		// LGT titles write their first-run file and ask to be started again.
		relaunch bool
		keys     string
		commands []uint16
		region   image.Rectangle
		hash     string
	}{
		// Buy an elixir from the paid shop on the Option tab and accept the call notice.
		{"axion", protocol.ZioAxion, "ARAM_ZIO_AXION_PACKAGE", false,
			"300 ok 100 ok 200 back 60 right 40 right 40 right 40 right 40 right 40 ok 60 ok 60 ok 60 num1 100 ok 100 ok 200",
			[]uint16{104}, image.Rect(50, 135, 190, 182), "72fff2898d36398f79a0ec07cfcd518478df7678d058ddbf05f1e276b0142dda"}, // "Purchased, see Valerius".
		// Accept the privacy notice; the server confirms the agreement.
		{"vancouver", protocol.ZioSports, "ARAM_ZIO_VANCOUVER_PACKAGE", true,
			"200 ok 100 ok 100 ok 100 ok 100 num1 200 num1 300 ok 100 num1 300",
			[]uint16{301}, image.Rect(40, 95, 200, 115), "8a4c45e5bb1512674ae04062a0fd250c00a8051e33f1e41b6785dac333baa6e8"}, // "Agreement accepted".
		{"kbo2010", protocol.ZioSports, "ARAM_ZIO_KBO2010_PACKAGE", true,
			// One agreement sends two records.
			"150 ok 100 ok 100 num1 200",
			[]uint16{301, 301}, image.Rect(60, 132, 180, 158), "4c273df2116f1a8ec9ba79869ad7c40845bf863b90392f3dad2b75a04761a41a"}, // "You agreed".
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			t.Setenv("ARAM_NETWORK_NUMBER", "01012341234")
			catalog := httptest.NewServer(http.NotFoundHandler())
			t.Cleanup(catalog.Close)
			state := t.TempDir()
			ctx := context.Background()
			var commands []uint16
			open := func() *NativeHandset {
				h := NewNativeHandset()
				h.cheatStore.baseURL = catalog.URL
				if err := h.ConfigureStateRoot(state); err != nil {
					t.Fatal(err)
				}
				f := h.factory.(application.Factory)
				exchange := f.SocketExchange
				f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
					reply, err := exchange(host, port, offset, frame, limit)
					if err != nil {
						t.Errorf("handset exchange: %v", err)
					} else if protocol.SocketEndpoint(host, port) == tc.service && len(frame) >= 6 {
						commands = append(commands, binary.LittleEndian.Uint16(frame[4:]))
					}
					return reply, err
				}
				h.factory = f
				if _, err := h.Open(ctx, frontend.OpenRequest{Path: path}); err != nil {
					t.Fatal(err)
				}
				if err := h.Execute(ctx, frontend.CommandStart); err != nil {
					t.Fatal(err)
				}
				return h
			}
			h := open()
			if tc.relaunch {
				for range 60 {
					if h.State() != frontend.StateRunning {
						break
					}
					if err := h.RunFrame(ctx); err != nil {
						t.Fatal(err)
					}
				}
				if err := h.Close(); err != nil {
					t.Fatal(err)
				}
				h.CloseNetwork()
				h = open()
			}
			t.Cleanup(func() { h.Close(); h.CloseNetwork() })
			playHandsetKeys(t, h, tc.keys)
			if !slices.Equal(commands, tc.commands) {
				t.Fatalf("commands %d, want %d", commands, tc.commands)
			}
			frame := h.VideoFrame().Image
			if frame == nil || !tc.region.In(frame.Bounds()) {
				t.Fatalf("missing screen region %v", tc.region)
			}
			pixels := image.NewRGBA(image.Rect(0, 0, tc.region.Dx(), tc.region.Dy()))
			draw.Draw(pixels, pixels.Bounds(), frame, tc.region.Min, draw.Src)
			if got := fmt.Sprintf("%x", sha256.Sum256(pixels.Pix)); got != tc.hash {
				t.Fatalf("screen %v digest %s, want %s", tc.region, got, tc.hash)
			}
		})
	}
}
