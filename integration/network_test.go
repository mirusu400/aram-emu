//go:build !js || !wasm

package integration

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-frontend/frontend"
)

type networkTestMachine struct {
	aramcore.Machine
	state        aramcore.State
	requests     []aramcore.NetworkRequest
	connected    bool
	disconnected bool
	received     []byte
}

func (m *networkTestMachine) State() aramcore.State { return m.state }
func (m *networkTestMachine) Start(context.Context) error {
	m.state = aramcore.StateRunning
	m.requests = []aramcore.NetworkRequest{{Sequence: 1, Connection: 1,
		Kind: aramcore.NetworkRequestConnect, Host: "192.0.2.10", Port: 17002, MaxReceiveBytes: 3}}
	return nil
}
func (*networkTestMachine) StepFrame(context.Context) error              { return nil }
func (*networkTestMachine) Close() error                                 { return nil }
func (m *networkTestMachine) NetworkRequests() []aramcore.NetworkRequest { return m.requests }
func (m *networkTestMachine) Reset(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.state, m.connected, m.requests = aramcore.StateReady, false, nil
	return nil
}
func (m *networkTestMachine) CompleteNetworkRequest(seq uint64, success bool) error {
	if len(m.requests) == 0 || seq != m.requests[0].Sequence {
		return fmt.Errorf("unexpected completion %d", seq)
	}
	kind := m.requests[0].Kind
	m.requests = m.requests[1:]
	if kind == aramcore.NetworkRequestConnect {
		m.connected = success
		if success {
			m.requests = append(m.requests, aramcore.NetworkRequest{Sequence: 2, Connection: 1,
				Kind: aramcore.NetworkRequestWrite, Data: []byte("score")})
		}
	}
	return nil
}
func (m *networkTestMachine) ReceiveNetworkData(id uint64, data []byte) error {
	if id != 1 || !m.connected || len(data) > 3 {
		return fmt.Errorf("unexpected receive on %d with %d bytes", id, len(data))
	}
	m.received = append(m.received, data...)
	return nil
}
func (m *networkTestMachine) DisconnectNetwork(id uint64) error {
	if id != 1 {
		return fmt.Errorf("unexpected disconnect %d", id)
	}
	m.disconnected = true
	return nil
}

func openNetworkTestBackend(t *testing.T, routes string) (*Backend, *networkTestMachine) {
	t.Helper()
	t.Setenv("ARAM_NETWORK_ROUTES", routes)
	machine := &networkTestMachine{state: aramcore.StateReady}
	backend := NewBackend(persistenceFactory{machine})
	t.Cleanup(func() { _ = backend.Close() })
	if _, err := backend.Open(context.Background(), frontend.OpenRequest{DisplayName: "test.dat", Data: syntheticEADS()}); err != nil {
		t.Fatal(err)
	}
	if err := backend.Execute(context.Background(), frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	return backend, machine
}

func TestProductNetworkReportsUnroutedConnectionFailure(t *testing.T) {
	backend, machine := openNetworkTestBackend(t, "")
	if err := backend.RunFrame(context.Background()); err != nil {
		t.Fatal(err)
	}
	if machine.connected || len(machine.requests) != 0 {
		t.Fatalf("unrouted connect stayed pending or succeeded: %+v", machine.requests)
	}
}

type networkTestWrapper struct {
	*networkTestMachine
	completions int
}

func (w *networkTestWrapper) Unwrap() aramcore.Machine { return w.networkTestMachine }
func (w *networkTestWrapper) CompleteNetworkRequest(seq uint64, success bool) error {
	w.completions++
	return w.networkTestMachine.CompleteNetworkRequest(seq, success)
}

func TestNetworkCallbacksUsePublishedMachine(t *testing.T) {
	wrapper := &networkTestWrapper{networkTestMachine: &networkTestMachine{state: aramcore.StateReady}}
	backend := &Backend{machine: wrapper}
	if err := backend.Execute(context.Background(), frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	if wrapper.completions != 1 || len(wrapper.requests) != 0 {
		t.Fatalf("completions through wrapper = %d, pending = %d", wrapper.completions, len(wrapper.requests))
	}
}

func TestProductNetworkRoutesTCPAndDeliversEOFInOrder(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			buf := make([]byte, 5)
			if _, err = io.ReadFull(conn, buf); err == nil {
				if !bytes.Equal(buf, []byte("score")) {
					err = fmt.Errorf("server got %q", buf)
				} else {
					_, err = conn.Write([]byte("ranking!"))
				}
			}
		}
		done <- err
	}()
	backend, machine := openNetworkTestBackend(t, "192.0.2.10:17002="+listener.Addr().String())
	deadline := time.Now().Add(5 * time.Second)
	for !machine.disconnected && time.Now().Before(deadline) {
		if err := backend.RunFrame(context.Background()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	if !machine.disconnected || string(machine.received) != "ranking!" || len(machine.requests) != 0 {
		t.Fatalf("disconnected=%v received=%q pending=%v", machine.disconnected, machine.received, machine.requests)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestNetworkResetClosesPeerOnlyAfterCoreAcceptsReset(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	backend, machine := openNetworkTestBackend(t, "192.0.2.10:17002="+listener.Addr().String())
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for deadline := time.Now().Add(5 * time.Second); !machine.connected && time.Now().Before(deadline); {
		if err := backend.RunFrame(context.Background()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	if !machine.connected {
		t.Fatal("handset did not complete its TCP connection")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := backend.Execute(ctx, frontend.CommandReset); err == nil || backend.network.peer == nil {
		t.Fatal("rejected reset released the active connection")
	}
	if err := backend.Execute(context.Background(), frontend.CommandReset); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); err != io.EOF || backend.network.peer != nil {
		t.Fatalf("reset left a live connection: %v", err)
	}
}
