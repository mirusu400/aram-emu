//go:build (windows || linux || darwin) && !android && !ios

package hostbackend

import (
	"github.com/mirusu400/aram-emu/integration"
	"github.com/mirusu400/aram-emu/systemintegration"
)

// NewDesktopBackend opens the local handset once for the desktop application.
func NewDesktopBackend() (*Backend, func() error) {
	handset := integration.NewNativeHandset()
	return newBackend(handset, systemintegration.NewBackend(DefaultSystemOptions())), handset.CloseNetwork
}
