package integration

import (
	"fmt"
	"os"

	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-networkd/client"
)

func networkRoutes(machine aramcore.Machine) (map[string]string, error) {
	if _, ok := unwrapMachine(machine).(aramcore.NetworkTransportMachine); !ok {
		return nil, nil
	}
	return client.ParseTCPRoutes(os.Getenv("ARAM_NETWORK_ROUTES"))
}

func (b *Backend) stepNetwork(machine aramcore.Machine) error {
	if _, supported := unwrapMachine(machine).(aramcore.NetworkTransportMachine); !supported {
		return nil
	}
	// Published wrappers serialize callbacks with cheat and execution state.
	transport, ok := machine.(aramcore.NetworkTransportMachine)
	if !ok {
		return fmt.Errorf("published machine does not forward its network transport")
	}
	if machine.State() != aramcore.StateRunning {
		b.network.Close()
		return nil
	}
	err := b.network.Advance(transport)
	if err != nil || machine.State() != aramcore.StateRunning {
		b.network.Close()
	}
	return err
}
