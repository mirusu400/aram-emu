package integration

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/server"
)

// The synthetic sender exposes the same guest outbox and token invalidation as
// a KTF SMS call. Its base machine and the receiver are opened by the product.
type virtualSMSSender struct {
	externalRequestMachine
	playback bool
}

func (s *virtualSMSSender) ReplayPlaybackActive() bool { return s.playback }
func (s *virtualSMSSender) LoadState(input io.Reader) error {
	if err := s.Machine.LoadState(input); err != nil {
		return err
	}
	s.requests[0].Sequence++
	return nil
}

func TestVirtualSMSBetweenConfiguredBackendsSurvivesLostRepliesAndSlotLoad(t *testing.T) {
	handler, err := server.New(filepath.Join(t.TempDir(), "rankings.json"), "0991")
	if err != nil {
		t.Fatal(err)
	}
	var sends, peeks, acks atomic.Int32
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/sms/peek":
			peeks.Add(1)
		case "/v1/sms/send":
			if sends.Add(1) == 1 {
				// The daemon committed the message, but the sender lost its reply.
				handler.ServeHTTP(httptest.NewRecorder(), r)
				http.Error(w, "response lost", 503)
				return
			}
		case "/v1/sms/ack":
			if acks.Add(1) == 1 {
				http.Error(w, "acknowledgement lost", 503)
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer host.Close()
	t.Setenv("ARAM_NETWORK_SERVER", host.URL)
	t.Setenv("ARAM_CHEAT_DATABASE", host.URL)
	t.Setenv("ARAM_CHEAT_DIR", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	jar := syntheticZIP(t, map[string][]byte{"client.bin4096": syntheticKTFBootstrapClient()})
	title := syntheticZIP(t, map[string][]byte{"01020304.jar": jar, "__adf__": []byte("PID:PD000001\nAID:01020304\nMClass:GameMain\n")})
	ctx := context.Background()
	open := func(number string) *Backend {
		t.Helper()
		t.Setenv("ARAM_NETWORK_NUMBER", number)
		b := NewBackend(nil)
		if err := b.ConfigureStateRoot(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Open(ctx, frontend.OpenRequest{Path: "synthetic.zip", Data: title}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = b.Close() })
		return b
	}
	sender, receiver := open("0991"), open("0992")
	payload := []byte{0, 0xb0, 0xa1, 0xff}
	guest := &virtualSMSSender{externalRequestMachine: externalRequestMachine{
		Machine: sender.currentMachine(), requests: []aramcore.ExternalRequest{{
			Sequence: 21, GuestNS: 120, Kind: aramcore.ExternalRequestSMS, Target: "0992", Data: payload,
		}},
	}}
	sender.machine = guest
	if !sender.VirtualSMSRelayAvailable() || !receiver.AcceptsSMSMessage() {
		t.Fatal("product failed to expose the configured relay or the KTF inbox")
	}
	guest.playback = true
	if sender.SendVirtualSMS(21) == nil {
		t.Fatal("playback allowed a virtual SMS send")
	}
	if _, err := sender.ReceiveVirtualSMS(); err == nil {
		t.Fatal("playback allowed a virtual SMS receive")
	}
	guest.playback = false
	if delivered, err := sender.ReceiveVirtualSMS(); err == nil || delivered || peeks.Load() != 0 {
		t.Fatal("a guest without a receiving inbox contacted the server")
	}
	if sender.SendVirtualSMS(20) == nil || sends.Load() != 0 {
		t.Fatal("stale or replayed SMS reached the server")
	}
	if sender.SendVirtualSMS(21) == nil || len(sender.ExternalRequests()) != 1 {
		t.Fatal("loss of delivery confirmation discarded the guest outbox")
	}
	if err := sender.Execute(ctx, frontend.CommandSaveState); err != nil {
		t.Fatal(err)
	}
	if err := sender.Execute(ctx, frontend.CommandLoadState); err != nil {
		t.Fatal(err)
	}
	if err := sender.SendVirtualSMS(22); err != nil || len(sender.ExternalRequests()) != 0 {
		t.Fatalf("send retry error %v, pending %v", err, sender.ExternalRequests())
	}
	if delivered, err := receiver.ReceiveVirtualSMS(); err == nil || delivered {
		t.Fatal("lost acknowledgement was reported as complete")
	}
	if err := receiver.Execute(ctx, frontend.CommandSaveState); err != nil {
		t.Fatal(err)
	}
	if err := receiver.Execute(ctx, frontend.CommandLoadState); err != nil {
		t.Fatal(err)
	}
	if delivered, err := receiver.ReceiveVirtualSMS(); !delivered || err != nil {
		t.Fatalf("receive retry = %v, %v", delivered, err)
	}
	if delivered, err := receiver.ReceiveVirtualSMS(); delivered || err != nil {
		t.Fatalf("mailbox after retry = %v, %v", delivered, err)
	}
	if err := receiver.Execute(ctx, frontend.CommandSaveState); err != nil {
		t.Fatal(err)
	}
	path, err := receiver.statePath(0)
	if err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	entry := append([]byte("0991\x04"), payload...)
	if n := bytes.Count(state, entry); n != 1 || sends.Load() != 2 || acks.Load() != 2 {
		t.Fatalf("KTF inbox entries = %d, sends = %d, ACKs = %d", n, sends.Load(), acks.Load())
	}
}
