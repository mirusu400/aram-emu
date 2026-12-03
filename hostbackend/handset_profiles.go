package hostbackend

import (
	"errors"

	"github.com/mirusu400/aram-frontend/frontend"
)

func (b *Backend) VirtualHandsetProfilesAvailable() bool {
	profiles, ok := b.application.(frontend.VirtualHandsetProfilesBackend)
	return ok && profiles.VirtualHandsetProfilesAvailable()
}

func (b *Backend) VirtualHandsetProfiles() (map[string]string, error) {
	if profiles, ok := b.application.(frontend.VirtualHandsetProfilesBackend); ok {
		return profiles.VirtualHandsetProfiles()
	}
	return nil, frontend.ErrHostEventUnsupported
}

func (b *Backend) SelectVirtualHandsetProfile(name string, create bool) error {
	b.openMu.Lock()
	defer b.openMu.Unlock()
	if b.active.State() != frontend.StateEmpty {
		return errors.New("Close the game to change handset profiles")
	}
	if profiles, ok := b.application.(frontend.VirtualHandsetProfilesBackend); ok {
		return profiles.SelectVirtualHandsetProfile(name, create)
	}
	return frontend.ErrHostEventUnsupported
}
