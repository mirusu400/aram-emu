package integration

import (
	"bytes"
	"strings"
	"testing"

	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-frontend/frontend"
)

type incomingSMSMachine struct {
	aramcore.Machine
	last   aramcore.HostEvent
	sender string
	body   []byte
}

func (*incomingSMSMachine) AcceptsSMSMessage() bool      { return true }
func (*incomingSMSMachine) AcceptsSMSNotification() bool { return true }
func (m *incomingSMSMachine) ReceiveSMSMessage(sender string, body []byte) error {
	m.sender, m.body = sender, body
	return nil
}
func (m *incomingSMSMachine) ReceiveHostEvent(event aramcore.HostEvent) error {
	m.last = event
	return nil
}

func TestVirtualSMSProductDelivery(t *testing.T) {
	m := &incomingSMSMachine{}
	b := &Backend{machine: m}
	if err := b.ReceiveTextSMS("01012345678", "가"); err != nil || m.sender != "01012345678" || !bytes.Equal(m.body, []byte{0xb0, 0xa1}) {
		t.Fatalf("handset message = %q %x, %v", m.sender, m.body, err)
	}
	for _, body := range []string{"🌈", strings.Repeat("가", 128)} {
		if err := b.ReceiveTextSMS("123", body); err == nil {
			t.Fatal("accepted unrepresentable SMS")
		}
	}
	e := frontend.HostEvent{Kind: frontend.HostEventSMSReceive, Words: [4]uint32{1, 2, 3, 4}}
	if err := b.ReceiveHostEvent(e); err != nil || m.last.Words != e.Words || m.last.Kind != aramcore.HostEventSMSReceive {
		t.Fatalf("notification = %+v, %v", m.last, err)
	}
}
