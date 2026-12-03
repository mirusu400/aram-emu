//go:build windows || darwin || linux

package integration

import (
	"bytes"
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

func openSMSFrameGame(t *testing.T, h *NativeHandset, path string) frontend.InputInfo {
	t.Helper()
	catalog := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(catalog.Close)
	h.cheatStore.baseURL = catalog.URL
	if path == "" {
		path = os.Getenv("ARAM_SMS_FIXTURE")
	}
	if path == "" {
		path = filepath.Join("testdata", "sms-inbox", "inbox.zip")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skip("build the SMS test game with make -C integration/testdata/sms-inbox fixture")
		}
	}
	info, err := h.Open(context.Background(), frontend.OpenRequest{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// The same normal-play path can be exercised against an original KTF or
// Raptor archive by setting ARAM_SMS_REFERENCE_PACKAGE.
func TestNativeHandsetAutomaticallyReceivesSMS(t *testing.T) {
	isolateHandsets(t)
	ctx := context.Background()
	receiver, sender := NewNativeHandset(), NewNativeHandset()
	t.Cleanup(func() { _ = sender.CloseNetwork() })
	t.Cleanup(func() { _ = receiver.CloseNetwork() })
	t.Cleanup(func() { _ = receiver.Close() })
	root := t.TempDir()
	if err := receiver.ConfigureStateRoot(root); err != nil {
		t.Fatal(err)
	}
	info := openSMSFrameGame(t, receiver, os.Getenv("ARAM_SMS_REFERENCE_PACKAGE"))
	number := receiver.VirtualHandsetNumber()
	payload := []byte{0x00, 0xb0, 0xa1, 0xff}
	for _, id := range []string{"00000000000000000000000000000001", "00000000000000000000000000000002"} {
		if err := sender.smsRelay.SendSMS(id, number, payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := receiver.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(8 * time.Second); ; {
		if err := receiver.RunFrame(ctx); err != nil {
			t.Fatal(err)
		}
		msg, err := receiver.smsRelay.PeekSMS()
		if err != nil {
			t.Fatal(err)
		}
		if msg == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("running handset did not collect both waiting messages")
		}
		time.Sleep(time.Millisecond)
	}
	if err := receiver.Execute(ctx, frontend.CommandSaveState); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, info.SHA256, "slot-0.aramstate"))
	if err != nil {
		t.Fatal(err)
	}
	entry := append([]byte(sender.VirtualHandsetNumber()+"\x04"), payload...)
	if count := bytes.Count(data, entry); count != 2 {
		t.Fatalf("saved %s inbox contains %d messages, want 2", info.ProfileID, count)
	}
	if err := receiver.Execute(ctx, frontend.CommandLoadState); err != nil {
		t.Fatal(err)
	}
}

func TestNativeSMSIsReadAndDrawnByWIPIGuest(t *testing.T) {
	isolateHandsets(t)
	ctx := context.Background()
	h, sender := NewNativeHandset(), NewNativeHandset()
	t.Cleanup(func() { _ = sender.CloseNetwork() })
	t.Cleanup(func() { _ = h.CloseNetwork() })
	t.Cleanup(func() { _ = h.Close() })
	openSMSFrameGame(t, h, "")
	if err := h.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	// Each text also appears elsewhere on screen. Compare the body drawn
	// from MC_SmsData to that line in the same frame, independent of fonts.
	for _, test := range []struct {
		id, text   string
		referenceY int
	}{
		{"00000000000000000000000000000001", "SMS INBOX", 18},
		{"00000000000000000000000000000002", sender.VirtualHandsetNumber(), 56},
	} {
		if err := sender.smsRelay.SendSMS(test.id, h.VirtualHandsetNumber(), []byte(test.text)); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(8 * time.Second); ; {
			if err := h.RunFrame(ctx); err != nil {
				t.Fatal(err)
			}
			if smsLineMatches(h.VideoFrame().Image, test.referenceY) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("guest did not draw %q as the message body", test.text)
			}
			time.Sleep(time.Millisecond)
		}
	}
}

func smsLineMatches(frame image.Image, referenceY int) bool {
	if frame == nil || !image.Rect(8, referenceY, 202, 114).In(frame.Bounds()) {
		return false
	}
	background := frame.At(8, referenceY)
	hasText := false
	for y := range 24 {
		for x := 8; x < 202; x++ {
			pixel := frame.At(x, referenceY+y)
			if pixel != frame.At(x, 90+y) {
				return false
			}
			hasText = hasText || pixel != background
		}
	}
	return hasText
}

type waitingSMSRelay struct {
	virtualSMSRelay
	started chan struct{}
	release chan struct{}
}

func (r *waitingSMSRelay) PeekSMS() (*protocol.SMSMessage, error) {
	close(r.started)
	<-r.release
	return r.virtualSMSRelay.PeekSMS()
}

func TestNativeSMSDoesNotBlockFramesOrDeliverAfterPause(t *testing.T) {
	isolateHandsets(t)
	h := NewNativeHandset()
	t.Cleanup(func() { _ = h.CloseNetwork() })
	t.Cleanup(func() { _ = h.Close() })
	ctx := context.Background()
	openSMSFrameGame(t, h, "")
	if err := h.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	relay := h.smsRelay
	if err := relay.SendSMS("00000000000000000000000000000001", h.VirtualHandsetNumber(), []byte("hold")); err != nil {
		t.Fatal(err)
	}
	slow := &waitingSMSRelay{virtualSMSRelay: relay, started: make(chan struct{}), release: make(chan struct{})}
	h.smsRelay = slow
	// Even if the test fails early, let the worker finish before closing its lease.
	t.Cleanup(func() {
		select {
		case <-slow.release:
		default:
			close(slow.release)
		}
	})
	advance := func() {
		t.Helper()
		frameResult := make(chan error, 1)
		go func() { frameResult <- h.RunFrame(ctx) }()
		select {
		case err := <-frameResult:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("slow mailbox blocked the frame")
		}
	}
	advance()
	select {
	case <-slow.started:
	case <-time.After(time.Second):
		t.Fatal("no background receive")
	}
	advance()
	if err := h.Execute(ctx, frontend.CommandPauseResume); err != nil {
		t.Fatal(err)
	}
	close(slow.release)
	h.smsMu.Lock()
	h.smsMu.Unlock()
	if msg, err := relay.PeekSMS(); err != nil || msg == nil {
		t.Fatalf("paused handset consumed the pending message: %v, %v", msg, err)
	}
}
