package hostbackend

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-emu/integration"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/client"
	"github.com/mirusu400/aram-networkd/server"
)

type virtualSMSAdapter struct {
	recordingAdapter
	sent uint64
}

type numberedHandsetAdapter struct{ recordingAdapter }

func (*numberedHandsetAdapter) VirtualHandsetNumber() string { return "09900123456" }

func TestVirtualHandsetNumberBeforeOpeningInput(t *testing.T) {
	if got := newBackend(&plainAdapter{}, &plainAdapter{}).VirtualHandsetNumber(); got != "" {
		t.Fatalf("unassigned number = %q", got)
	}
	b := newBackend(&numberedHandsetAdapter{}, &plainAdapter{})
	if got := b.VirtualHandsetNumber(); got != "09900123456" {
		t.Fatalf("pre-launch number = %q", got)
	}
	if _, err := b.Open(context.Background(), frontend.OpenRequest{Firmware: true}); err != nil {
		t.Fatal(err)
	}
	if got := b.VirtualHandsetNumber(); got != "09900123456" {
		t.Fatalf("handset number while firmware active = %q", got)
	}
}

func (*virtualSMSAdapter) VirtualSMSRelayAvailable() bool   { return true }
func (*virtualSMSAdapter) ReceiveVirtualSMS() (bool, error) { return true, nil }
func (a *virtualSMSAdapter) SendVirtualSMS(sequence uint64) error {
	a.sent = sequence
	a.ClearExternalRequests(sequence)
	return nil
}

func TestVirtualSMSRelayUsesCurrentAdapterAndTranslatedHead(t *testing.T) {
	app := &virtualSMSAdapter{}
	app.requests = []frontend.ExternalRequest{{Sequence: 91, Kind: frontend.ExternalRequestSMS, Target: "123", Data: []byte("hi")}}
	b := newBackend(app, &plainAdapter{})
	queue := b.ExternalRequests()
	if len(queue) != 1 || queue[0].Sequence == 91 || !b.VirtualSMSRelayAvailable() {
		t.Fatalf("relay queue = %+v", queue)
	}
	if err := b.SendVirtualSMS(queue[0].Sequence); err != nil || app.sent != 91 {
		t.Fatalf("sent sequence=%d err=%v", app.sent, err)
	}
	if err := b.SendVirtualSMS(queue[0].Sequence); err == nil {
		t.Fatal("stale token accepted")
	}
	if _, err := b.Open(context.Background(), frontend.OpenRequest{Firmware: true}); err != nil {
		t.Fatal(err)
	}
	if b.VirtualSMSRelayAvailable() {
		t.Fatal("relay leaked from application to firmware")
	}
	if yes, err := b.ReceiveVirtualSMS(); yes || !errors.Is(err, frontend.ErrHostEventUnsupported) {
		t.Fatalf("unsupported firmware receive = %v, %v", yes, err)
	}
}

func TestSMSUnsupportedOnPlainAndFirmwareAdapters(t *testing.T) {
	backend := newBackend(&plainAdapter{}, &plainAdapter{})
	for _, request := range []frontend.OpenRequest{{Path: "title.zip"}, {Path: "firmware", Firmware: true}} {
		if _, err := backend.Open(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		if backend.AcceptsSMSMessage() || backend.AcceptsSMSNotification() {
			t.Fatalf("%s advertised an SMS receiver", request.Path)
		}
		if err := backend.ReceiveTextSMS("123", "message"); !errors.Is(err, frontend.ErrHostEventUnsupported) {
			t.Fatalf("%s text SMS error = %v", request.Path, err)
		}
		if err := backend.ReceiveHostEvent(frontend.HostEvent{Kind: frontend.HostEventSMSReceive}); !errors.Is(err, frontend.ErrHostEventUnsupported) {
			t.Fatalf("%s notification error = %v", request.Path, err)
		}
	}
}

// ARAM_SMS_REFERENCE_PACKAGE selects the local Dragonroad (KTF) or Nurse
// Tycoon 2 (Raptor) ZIP. Only synthetic message bytes are embedded here.
func TestReferenceSMSInboxThroughProduct(t *testing.T) {
	path := os.Getenv("ARAM_SMS_REFERENCE_PACKAGE")
	if path == "" {
		t.Skip("ARAM_SMS_REFERENCE_PACKAGE is not set")
	}
	temporary := t.TempDir()
	t.Setenv("APPDATA", temporary)
	t.Setenv("XDG_CONFIG_HOME", temporary)
	t.Setenv("ARAM_CHEAT_DIR", temporary)
	t.Setenv("ARAM_HTTP_ROUTES", "")
	t.Setenv("ARAM_RANKING_SERVER", "")
	catalog := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(catalog.Close)
	t.Setenv("ARAM_CHEAT_DATABASE", catalog.URL)
	handler, err := server.New(filepath.Join(temporary, "rankings.json"), "0992")
	if err != nil {
		t.Fatal(err)
	}
	network := httptest.NewServer(handler)
	t.Cleanup(network.Close)
	t.Setenv("ARAM_NETWORK_SERVER", network.URL)
	t.Setenv("ARAM_NETWORK_NUMBER", "0992")
	backend := NewBackend(Options{System: DefaultSystemOptions()})
	t.Cleanup(func() { _ = backend.Close() })
	root := filepath.Join(temporary, "states")
	if err := backend.application.(*integration.Backend).ConfigureStateRoot(root); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	info, err := backend.Open(ctx, frontend.OpenRequest{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	profiles := map[string]string{
		"4b8c8f5ff7d61e1964eb8784d60997bcf977050a9df96cf853a9643109fec7ce": "wipi-1.2.1/ktf/generic",
		"5d0ba9495592a5543987fe5b95ab3629fd7a9f57eee8fa5f6ad2909828ed6cd1": "wipi-1.2.1/lgt/raptor",
	}
	expected, ok := profiles[info.SHA256]
	if !ok {
		t.Fatalf("unexpected reference package SHA-256 %s", info.SHA256)
	}
	if info.ProfileID != expected {
		t.Fatalf("profile = %s, want %s", info.ProfileID, expected)
	}
	if err := backend.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	if !backend.AcceptsSMSMessage() {
		t.Fatalf("%s has no SMS inbox after starting", info.ProfileID)
	}
	const sender = "01031415926"
	if err := backend.ReceiveTextSMS(sender, "ARAM SMS 가"); err != nil {
		t.Fatal(err)
	}
	peer, err := client.NewNetworkSession(network.URL, "0991")
	if err != nil {
		t.Fatal(err)
	}
	wireBody := []byte{0, 0xb0, 0xa1, 0xff}
	if err := peer.SendSMS("00000000000000000000000000000001", "0992", wireBody); err != nil {
		t.Fatal(err)
	}
	if got, err := backend.ReceiveVirtualSMS(); !got || err != nil {
		t.Fatalf("network SMS = %v, %v", got, err)
	}
	if err := backend.Execute(ctx, frontend.CommandSaveState); err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadFile(filepath.Join(root, info.SHA256, "slot-0.aramstate"))
	if err != nil {
		t.Fatal(err)
	}
	// The core stores each sender followed by the one-byte payload length
	// and the handset bytes. 가 encodes as B0 A1 in EUC-KR.
	entry := []byte(sender + "\x0bARAM SMS \xb0\xa1")
	if !bytes.Contains(state, entry) || !bytes.Contains(state, append([]byte("0991\x04"), wireBody...)) {
		t.Fatalf("%s saved state is missing the delivered sender/body pair", info.ProfileID)
	}
	if err := backend.Execute(ctx, frontend.CommandLoadState); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s saved both the manual and Networkd messages and restored the inbox state", info.ProfileID)
}
