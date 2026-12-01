package integration

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	aramcore "github.com/mirusu400/aram-core/core"
)

// A guest destination is connected only when the operator has explicitly
// mapped it to a replacement server. Core handles its built-in local services
// before a connect request reaches this boundary.
func networkRoutes(machine aramcore.Machine) (map[string]string, error) {
	if _, ok := unwrapMachine(machine).(aramcore.NetworkTransportMachine); !ok {
		return nil, nil
	}
	config := strings.TrimSpace(os.Getenv("ARAM_NETWORK_ROUTES"))
	if config == "" {
		return nil, nil
	}
	routes := make(map[string]string)
	for _, pair := range strings.Split(config, ",") {
		guest, server, found := strings.Cut(pair, "=")
		source, okSource := networkEndpoint(guest)
		target, okTarget := networkEndpoint(server)
		if !found || !okSource || !okTarget {
			return nil, fmt.Errorf("invalid ARAM_NETWORK_ROUTES entry %q: expected guest:port=server:port", pair)
		}
		if _, exists := routes[source]; exists {
			return nil, fmt.Errorf("duplicate ARAM_NETWORK_ROUTES destination %q", source)
		}
		routes[source] = target
	}
	return routes, nil
}

func networkEndpoint(s string) (string, bool) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(s))
	number, numberErr := strconv.ParseUint(port, 10, 16)
	if err != nil || numberErr != nil || number == 0 || host == "" || strings.ContainsAny(host, " \t\r\n=/*") {
		return "", false
	}
	return net.JoinHostPort(strings.ToLower(host), strconv.FormatUint(number, 10)), true
}

// GNEX32 owns one active handset connection. All guest calls and peer fields
// here are serialized by Backend.operationMu. Workers only exchange copied
// bytes and operation results with that thread.
type hostNetwork struct {
	routes map[string]string
	peer   *networkPeer
}

type networkPeer struct {
	id       uint64
	ctx      context.Context
	cancel   context.CancelFunc
	dialed   chan net.Conn
	conn     net.Conn
	incoming chan []byte
	written  chan bool
}

func (n *hostNetwork) close() {
	if p := n.peer; p != nil {
		p.cancel()
		if p.conn != nil {
			_ = p.conn.Close()
		}
		n.peer = nil
	}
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
		b.network.close()
		return nil
	}
	err := b.network.advance(transport)
	if err != nil || machine.State() != aramcore.StateRunning {
		b.network.close()
	}
	return err
}

func (n *hostNetwork) advance(m aramcore.NetworkTransportMachine) error {
	if requests := m.NetworkRequests(); len(requests) != 0 {
		request := requests[0]
		if err := request.Validate(); err != nil {
			return err
		}
		switch request.Kind {
		case aramcore.NetworkRequestDisconnect:
			if n.peer != nil && n.peer.id == request.Connection {
				n.close()
			}
			return m.CompleteNetworkRequest(request.Sequence, true)
		case aramcore.NetworkRequestConnect:
			return n.connect(m, request)
		case aramcore.NetworkRequestWrite:
			p := n.peer
			if p == nil || p.id != request.Connection || p.conn == nil {
				return m.CompleteNetworkRequest(request.Sequence, false)
			}
			if p.written == nil {
				p.written = writeNetworkData(p.conn, request.Data)
			}
			select {
			case success := <-p.written:
				p.written = nil
				if !success {
					n.close()
				}
				return m.CompleteNetworkRequest(request.Sequence, success)
			default:
			}
		}
	}
	if p := n.peer; p != nil && p.conn != nil {
		select {
		case data, open := <-p.incoming:
			if !open {
				n.close()
				return m.DisconnectNetwork(p.id)
			}
			return m.ReceiveNetworkData(p.id, data)
		default:
		}
	}
	return nil
}

func (n *hostNetwork) connect(m aramcore.NetworkTransportMachine, request aramcore.NetworkRequest) error {
	source := net.JoinHostPort(strings.ToLower(request.Host), strconv.Itoa(int(request.Port)))
	target, ok := n.routes[source]
	if !ok {
		return m.CompleteNetworkRequest(request.Sequence, false)
	}
	if n.peer == nil || n.peer.id != request.Connection {
		n.close()
		ctx, cancel := context.WithCancel(context.Background())
		p := &networkPeer{id: request.Connection, ctx: ctx, cancel: cancel, dialed: make(chan net.Conn)}
		n.peer = p
		go func() {
			dialer := net.Dialer{Timeout: 10 * time.Second}
			conn, _ := dialer.DialContext(ctx, "tcp", target)
			select {
			case p.dialed <- conn: // The frame thread now owns conn.
			case <-ctx.Done():
				if conn != nil {
					_ = conn.Close()
				}
			}
		}()
	}
	p := n.peer
	select {
	case conn := <-p.dialed:
		if conn == nil {
			n.close()
			return m.CompleteNetworkRequest(request.Sequence, false)
		}
		p.conn = conn
		p.incoming = readNetworkData(p.ctx, conn, int(request.MaxReceiveBytes))
		return m.CompleteNetworkRequest(request.Sequence, true)
	default:
		return nil
	}
}

func writeNetworkData(conn net.Conn, data []byte) chan bool {
	done := make(chan bool, 1)
	go func() {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		count, err := conn.Write(data)
		done <- err == nil && count == len(data)
	}()
	return done
}

func readNetworkData(ctx context.Context, conn net.Conn, maxBytes int) chan []byte {
	packets := make(chan []byte, 1)
	go func() {
		defer close(packets)
		for {
			packet := make([]byte, min(maxBytes, 32<<10))
			n, err := conn.Read(packet)
			if n > 0 {
				select {
				case packets <- packet[:n]:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return packets
}
