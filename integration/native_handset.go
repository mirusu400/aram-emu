//go:build windows || darwin || linux

package integration

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/mirusu400/aram-emu/internal/productconfig"
	"github.com/mirusu400/aram-networkd/client"
	"github.com/mirusu400/aram-networkd/desktop"
)

// RunFrame checks the handset mailbox during normal play. Headless and
// single-frame execution remain independent of wall time and incoming mail.
func (h *NativeHandset) RunFrame(ctx context.Context) error {
	return h.Backend.runFrame(ctx, true)
}

// NativeHandset keeps the virtual phone number for the lifetime of the app.
// Backend.Close only closes the current title and may be followed by Open.
type NativeHandset struct {
	*Backend
	local           *desktop.Session
	profilesEnabled bool
}

func NewNativeHandset() *NativeHandset {
	if os.Getenv("ARAM_NETWORK_SERVER") != "" {
		return &NativeHandset{Backend: NewBackend(nil)}
	}
	root, err := os.UserConfigDir()
	if err == nil {
		var handset *NativeHandset
		handset, err = openNativeHandset(filepath.Join(root, "ARAM", "network"), os.Getenv("ARAM_NETWORK_NUMBER"))
		if name := os.Getenv("ARAM_NETWORK_PROFILE"); err == nil && name != "" && handset.profilesEnabled {
			if err = handset.SelectVirtualHandsetProfile(name, false); err != nil {
				_ = handset.CloseNetwork()
			}
		}
		if err == nil {
			return handset
		}
	}
	log.Printf("local virtual network: %v", err)
	return &NativeHandset{Backend: NewBackend(nil)}
}

func openNativeHandset(directory, number string) (*NativeHandset, error) {
	local, err := desktop.Open(directory, number)
	if err != nil {
		return nil, err
	}
	session, err := client.NewEmbeddedSession(local.Handler, local.Number)
	if err != nil {
		local.Close()
		return nil, fmt.Errorf("open embedded handset: %w", err)
	}
	return &NativeHandset{Backend: newApplicationBackend(nil, session), local: local, profilesEnabled: number == ""}, nil
}

func (h *NativeHandset) VirtualHandsetProfilesAvailable() bool { return h.profilesEnabled }

func (h *NativeHandset) VirtualHandsetProfiles() (map[string]string, error) {
	h.operationMu.Lock()
	defer h.operationMu.Unlock()
	if !h.profilesEnabled || h.local == nil {
		return nil, errors.New("Handset profiles are unavailable")
	}
	return h.local.Profiles()
}

func (h *NativeHandset) SelectVirtualHandsetProfile(name string, create bool) error {
	h.smsMu.Lock()
	defer h.smsMu.Unlock()
	h.operationMu.Lock()
	defer h.operationMu.Unlock()
	if !h.profilesEnabled || h.local == nil {
		return errors.New("Handset profiles are unavailable")
	}
	if h.currentMachine() != nil {
		return errors.New("Close the game to change handset profiles")
	}
	next, err := h.local.SelectProfile(name, create)
	if err != nil || next == h.local {
		return err
	}
	session, err := client.NewEmbeddedSession(next.Handler, next.Number)
	if err != nil {
		next.Close()
		return err
	}
	previous := h.local
	factory, relay := productconfig.ApplicationFactoryWithSession(session)
	h.mu.Lock()
	h.factory, h.smsRelay = factory, relay
	h.mu.Unlock()
	h.local = next
	return previous.Close()
}

// CloseNetwork releases the handset number when the application exits.
func (h *NativeHandset) CloseNetwork() error {
	h.smsMu.Lock()
	defer h.smsMu.Unlock()
	h.operationMu.Lock()
	defer h.operationMu.Unlock()
	h.mu.Lock()
	h.smsRelay = nil
	h.mu.Unlock()
	if h.local == nil {
		return nil
	}
	previous := h.local
	h.local = nil
	return previous.Close()
}
