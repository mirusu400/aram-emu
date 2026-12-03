//go:build windows || darwin || linux

package integration

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/mirusu400/aram-networkd/client"
	"github.com/mirusu400/aram-networkd/desktop"
)

// NativeHandset keeps the virtual phone number for the lifetime of the app.
// Backend.Close only closes the current title and may be followed by Open.
type NativeHandset struct {
	*Backend
	local *desktop.Session
}

func NewNativeHandset() *NativeHandset {
	if os.Getenv("ARAM_NETWORK_SERVER") != "" {
		return &NativeHandset{Backend: NewBackend(nil)}
	}
	root, err := os.UserConfigDir()
	if err == nil {
		var handset *NativeHandset
		handset, err = openNativeHandset(filepath.Join(root, "ARAM", "network"), os.Getenv("ARAM_NETWORK_NUMBER"))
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
	return &NativeHandset{Backend: newApplicationBackend(nil, session), local: local}, nil
}

// CloseNetwork releases the handset number when the application exits.
func (h *NativeHandset) CloseNetwork() error {
	if h.local == nil {
		return nil
	}
	return h.local.Close()
}
