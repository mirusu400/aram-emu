//go:build windows || linux || darwin

package integration

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-networkd/server"
)

func isolateHandsets(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	for _, variable := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(variable, root)
	}
	for _, variable := range []string{"ARAM_NETWORK_NUMBER", "ARAM_NETWORK_PROFILE", "ARAM_NETWORK_SERVER", "ARAM_RANKING_SERVER", "ARAM_RANKING_NUMBER", "ARAM_HTTP_ROUTES"} {
		t.Setenv(variable, "")
	}
}

func TestNativeHandsetsShareNetworkWithoutConfiguration(t *testing.T) {
	isolateHandsets(t)
	open := func() *NativeHandset {
		t.Helper()
		h := NewNativeHandset()
		t.Cleanup(func() { _ = h.CloseNetwork() })
		if !h.VirtualSMSRelayAvailable() || h.VirtualHandsetNumber() == "" {
			t.Fatal("built-in handset missing")
		}
		return h
	}
	first, second := open(), open()
	a, b := first.VirtualHandsetNumber(), second.VirtualHandsetNumber()
	if a == b {
		t.Fatal("concurrent handsets have the same address")
	}
	data := []byte{0, 0xb0, 0xa1, 0xff}
	const id = "00000000000000000000000000000042"
	if err := second.smsRelay.SendSMS(id, a, data); err != nil {
		t.Fatal(err)
	}
	rankings := first.factory.(application.Factory).RankingExchange
	form := []byte("gamename=welusia&order=a&phonenumber=000&score=17")
	if status, _ := rankings("POST", "http://wrs.welus.com/game/updaterank.asp", form); status != 200 {
		t.Fatalf("score update %d", status)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if next := open(); next.VirtualHandsetNumber() == a {
		t.Fatal("closing a title released the live app's number")
	} else {
		_ = next.CloseNetwork()
	}
	if err := first.CloseNetwork(); err != nil {
		t.Fatal(err)
	}
	restarted := open()
	if restarted.VirtualHandsetNumber() != a {
		t.Fatal("number did not survive relaunch")
	}
	msg, err := restarted.smsRelay.PeekSMS()
	if err != nil || msg == nil || msg.Sender != b || !bytes.Equal(msg.Payload, data) {
		t.Fatalf("message %v, %v", msg, err)
	}
	if err := restarted.smsRelay.AckSMS(id); err != nil {
		t.Fatal(err)
	}
	otherRanks := second.factory.(application.Factory).RankingExchange
	status, board := otherRanks("POST", "http://wrs.welus.com/game/viewrank.asp", []byte("gamename=welusia&order=a&phonenumber=000&count=2"))
	if status != 200 || !strings.Contains(string(board), a+"|17") {
		t.Fatalf("rank %d, %q", status, board)
	}
}

func TestNativeHandsetUsesConfiguredServerWithoutLocalStore(t *testing.T) {
	isolateHandsets(t)
	handler, err := server.New(filepath.Join(t.TempDir(), "ranks.json"), "001")
	if err != nil {
		t.Fatal(err)
	}
	remote := httptest.NewServer(handler)
	defer remote.Close()
	t.Setenv("ARAM_NETWORK_SERVER", remote.URL)
	t.Setenv("ARAM_NETWORK_NUMBER", "002")
	h := NewNativeHandset()
	defer h.CloseNetwork()
	if h.local != nil || h.VirtualHandsetNumber() != "002" {
		t.Fatalf("unexpected handset %q", h.VirtualHandsetNumber())
	}
	const id = "00000000000000000000000000000043"
	if err = h.smsRelay.SendSMS(id, "002", []byte("test")); err != nil {
		t.Fatal(err)
	}
	if msg, err := h.smsRelay.PeekSMS(); err != nil || msg == nil || msg.Sender != "002" {
		t.Fatalf("external mailbox = %v, %v", msg, err)
	}
	root, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "ARAM", "network")); !os.IsNotExist(err) {
		t.Fatalf("unexpected local store: %v", err)
	}
}

func TestNativeHandsetProfilesKeepOfflineMessagesAfterReversedLaunch(t *testing.T) {
	isolateHandsets(t)
	open := func(profile string) *NativeHandset {
		t.Helper()
		t.Setenv("ARAM_NETWORK_PROFILE", profile)
		h := NewNativeHandset()
		t.Cleanup(func() { _ = h.CloseNetwork() })
		return h
	}
	a, b := open(""), open("")
	for h, name := range map[*NativeHandset]string{a: "내 폰", b: "친구 폰"} {
		if err := h.SelectVirtualHandsetProfile(name, true); err != nil {
			t.Fatal(err)
		}
	}
	anum, bnum := a.VirtualHandsetNumber(), b.VirtualHandsetNumber()
	if err := a.CloseNetwork(); err != nil {
		t.Fatal(err)
	}
	id := "00000000000000000000000000000007"
	if err := b.smsRelay.SendSMS(id, anum, []byte("offline")); err != nil {
		t.Fatal(err)
	}
	if err := b.CloseNetwork(); err != nil {
		t.Fatal(err)
	}
	b, a = open("친구 폰"), open("내 폰")
	if b.VirtualHandsetNumber() != bnum || a.VirtualHandsetNumber() != anum {
		t.Fatal("profile numbers changed on reversed launch")
	}
	if msg, err := b.smsRelay.PeekSMS(); err != nil || msg != nil {
		t.Fatalf("wrong recipient: %v, %v", msg, err)
	}
	if msg, err := a.smsRelay.PeekSMS(); err != nil || msg == nil || msg.ID != id || msg.Sender != bnum {
		t.Fatalf("offline message: %v, %v", msg, err)
	}
	t.Setenv("ARAM_NETWORK_NUMBER", "001")
	explicit := open("내 폰")
	if explicit.VirtualHandsetProfilesAvailable() || explicit.VirtualHandsetNumber() != "001" {
		t.Fatal("explicit number did not override the profile")
	}
}
