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
)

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
	if !bytes.Contains(state, entry) {
		t.Fatalf("%s saved state is missing the delivered sender/body pair", info.ProfileID)
	}
	if err := backend.Execute(ctx, frontend.CommandLoadState); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s saved the sender and EUC-KR body and restored the inbox state", info.ProfileID)
}
