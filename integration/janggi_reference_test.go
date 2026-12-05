//go:build windows || darwin || linux

package integration

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
	"github.com/mirusu400/aram-networkd/server"
)

func referenceJanggiPackage(t *testing.T) string {
	t.Helper()
	path := os.Getenv("ARAM_JANGGI_PACKAGE")
	if path == "" {
		t.Skip("ARAM_JANGGI_PACKAGE is not set")
	}
	return path
}

type referenceJanggiHandset struct {
	*NativeHandset
	notice  bool
	sent    []protocol.JanggiRequest
	replies [][]byte
}

func openReferenceJanggi(t *testing.T, path, catalogURL string) *referenceJanggiHandset {
	t.Helper()
	handset := &referenceJanggiHandset{NativeHandset: NewNativeHandset()}
	t.Cleanup(func() { _ = handset.CloseNetwork() })
	t.Cleanup(func() { _ = handset.Close() })
	handset.cheatStore.baseURL = catalogURL
	if err := handset.ConfigureStateRoot(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	factory := handset.factory.(application.Factory)
	exchange := factory.SocketExchange
	factory.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
		reply, err := exchange(host, port, offset, frame, limit)
		if err == nil && protocol.SocketEndpoint(host, port) == "janggi" {
			if req, parseErr := protocol.ParseJanggi(frame); parseErr == nil {
				handset.sent = append(handset.sent, req)
				if req.Category == 2 && len(reply) > 64 {
					handset.notice = true
				}
			}
			if len(reply) > 0 {
				handset.replies = append(handset.replies, reply)
			}
		}
		return reply, err
	}
	handset.factory = factory
	ctx := context.Background()
	info, err := handset.Open(ctx, frontend.OpenRequest{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if info.SHA256 != "06369c8db97fb4e28165297ac2557c0de050dfb6986ea429d3411ffedfa891b9" {
		t.Fatalf("unexpected Jinjja Janggi archive %s", info.SHA256)
	}
	if err := handset.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	return handset
}

func (h *referenceJanggiHandset) sawCommand(op byte) bool {
	for _, req := range h.sent {
		if req.Category == 5 && req.Command == op {
			return true
		}
	}
	return false
}

func (h *referenceJanggiHandset) sawReply(op byte) bool {
	return h.lastReply(op) != nil
}

func (h *referenceJanggiHandset) lastReply(op byte) []byte {
	for i := len(h.replies) - 1; i >= 0; i-- {
		packet := h.replies[i]
		if len(packet) >= 56 && string(packet[48:52]) == "MN\x05\x04" && packet[52] == op && packet[53] == 0 {
			return packet
		}
	}
	return nil
}

func TestReferenceJanggiOnline(t *testing.T) {
	path := referenceJanggiPackage(t)
	catalog := httptest.NewServer(http.NotFoundHandler())
	defer catalog.Close()
	t.Run("embedded", func(t *testing.T) {
		isolateHandsets(t)
		playReferenceJanggi(t, path, catalog.URL, false)
	})
	t.Run("shared-server", func(t *testing.T) {
		isolateHandsets(t)
		handler, err := server.New(filepath.Join(t.TempDir(), "network.json"), "101")
		if err != nil {
			t.Fatal(err)
		}
		network := httptest.NewServer(handler)
		defer network.Close()
		t.Setenv("ARAM_NETWORK_SERVER", network.URL)
		playReferenceJanggi(t, path, catalog.URL, true)
	})
}

func playReferenceJanggi(t *testing.T, path, catalogURL string, remote bool) {
	t.Helper()
	if remote {
		t.Setenv("ARAM_NETWORK_NUMBER", "101")
	}
	first := openReferenceJanggi(t, path, catalogURL)
	if remote {
		t.Setenv("ARAM_NETWORK_NUMBER", "102")
	}
	second := openReferenceJanggi(t, path, catalogURL)
	a := func(keys string) { playHandsetKeys(t, first.NativeHandset, keys, second.NativeHandset) }
	b := func(keys string) { playHandsetKeys(t, second.NativeHandset, keys, first.NativeHandset) }
	// Both games continue running while the user operates the other handset.
	a("30 ok")
	b("ok 20")
	a("ok")
	b("ok 20")
	a("ok")
	b("ok 25")
	a("ok")
	b("ok 25")
	for _, h := range []*referenceJanggiHandset{first, second} {
		if !h.notice || !h.sawCommand(0x00) || !h.sawReply(0x40) || !h.sawCommand(0x05) {
			t.Fatal("the game did not read the notice, log in and request its lobby profile")
		}
	}
	if first.VirtualHandsetNumber() == second.VirtualHandsetNumber() {
		t.Fatal("the two clients need distinct handset identities")
	}
	// Open the room list and create a game with the original default settings.
	a("ok 30 num0 30 ok 40")
	if !first.sawCommand(0x10) || !first.sawReply(0x54) {
		t.Fatal("first handset could not create a room")
	}
	first.replies = nil
	b("ok 30 ok 80")
	if !second.sawCommand(0x11) || !second.sawReply(0x54) || !first.sawReply(0x54) {
		t.Fatal("second handset did not find and join the first handset's room")
	}
	// Acknowledge the visitor and let each player choose the default formation.
	a("ok 15")
	b("ok 20")
	a("ok 35")
	if !first.sawReply(0x55) || !second.sawReply(0x55) {
		t.Fatal("both games must receive the opening position")
	}
	// Advance each central pawn, allowing the peer's move animation to finish.
	a("ok up ok 276")
	b("ok up ok 250")
	board := first.lastReply(0x59)
	if !first.sawCommand(0x19) || !second.sawCommand(0x19) || len(board) != 100 ||
		!bytes.Equal(board, second.lastReply(0x59)) || binary.LittleEndian.Uint16(board[60:62]) != 2 {
		t.Fatal("the two games did not exchange two moves and receive the same new position")
	}

	// Resign from the in-game menu and decline the rematch on both handsets.
	a("star down down ok 35 star 270 hash 35")
	b("hash 60")
	loss, win := first.lastReply(0x45), second.lastReply(0x45)
	if !first.sawReply(0x56) || !second.sawReply(0x56) ||
		len(loss) != 116 || len(win) != 116 || binary.LittleEndian.Uint32(loss[88:]) != 1 ||
		binary.LittleEndian.Uint32(win[84:]) != 1 || !first.sawReply(0x70) || !second.sawReply(0x70) {
		t.Fatal("both games must return to the lobby with the reported win and loss")
	}
}
