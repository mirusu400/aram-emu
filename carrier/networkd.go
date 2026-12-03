package carrier

import (
	"github.com/mirusu400/aram-core/netauth"
	"github.com/mirusu400/aram-networkd"
)

// AuthdRaptorNet preserves the original adapter, including the optional
// completion method for synchronous-only backends.
func AuthdRaptorNet(backend networkd.NetBackend) netauth.Backend {
	if backend == nil {
		return nil
	}
	if _, ok := backend.(netauth.CompletionSource); ok {
		return backend
	}
	return synchronousBackend{backend}
}

type synchronousBackend struct{ networkd.NetBackend }

func (synchronousBackend) Complete(netauth.Call) *netauth.Completion { return nil }
