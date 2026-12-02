package integration

import (
	"errors"
	"unicode/utf8"

	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-frontend/frontend"
	"golang.org/x/text/encoding/korean"
)

func (backend *Backend) AcceptsSMSMessage() bool {
	inbox, ok := backend.currentMachine().(aramcore.SMSMessageReceiver)
	return ok && inbox.AcceptsSMSMessage()
}

func (backend *Backend) ReceiveTextSMS(sender, body string) error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	inbox, ok := backend.currentMachine().(aramcore.SMSMessageReceiver)
	if !ok || !inbox.AcceptsSMSMessage() {
		return frontend.ErrHostEventUnsupported
	}
	// Each valid character occupies at least one handset byte. Reject long
	// pasted input before allocating an encoded copy.
	if utf8.RuneCountInString(body) > aramcore.MaxSMSPayloadBytes {
		return errors.New("Message exceeds 255 encoded bytes")
	}
	if len(sender) == 0 || len(sender) > aramcore.MaxSMSAddressBytes {
		return errors.New("Use 1 to 12 digits for the sender number")
	}
	for i := range len(sender) {
		if sender[i] < '0' || sender[i] > '9' {
			return errors.New("Use 1 to 12 digits for the sender number")
		}
	}
	payload, err := korean.EUCKR.NewEncoder().String(body)
	if err != nil {
		return errors.New("Message contains a character outside the handset character set")
	}
	if len(payload) > aramcore.MaxSMSPayloadBytes {
		return errors.New("Message exceeds 255 encoded bytes")
	}
	return inbox.ReceiveSMSMessage(sender, []byte(payload))
}

func (backend *Backend) AcceptsSMSNotification() bool {
	source, ok := unwrapMachine(backend.currentMachine()).(interface{ AcceptsSMSNotification() bool })
	return ok && source.AcceptsSMSNotification()
}

func (backend *Backend) ReceiveHostEvent(event frontend.HostEvent) error {
	if err := event.Validate(); err != nil {
		return err
	}
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	receiver, ok := backend.currentMachine().(aramcore.HostEventReceiver)
	if !ok {
		return frontend.ErrHostEventUnsupported
	}
	if event.Kind == frontend.HostEventSMSReceive && !backend.AcceptsSMSNotification() {
		return frontend.ErrHostEventUnsupported
	}
	return receiver.ReceiveHostEvent(aramcore.HostEvent{
		Kind: aramcore.HostEventKind(event.Kind), Words: event.Words,
		Data: append([]byte(nil), event.Data...),
	})
}
