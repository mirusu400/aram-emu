package hostbackend

import "github.com/mirusu400/aram-frontend/frontend"

func (b *Backend) AcceptsSMSMessage() bool {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	inbox, ok := b.active.(frontend.SMSMessageBackend)
	return b.externalRequestOpens == 0 && ok && inbox.AcceptsSMSMessage()
}

func (b *Backend) ReceiveTextSMS(sender, body string) error {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	inbox, ok := b.active.(frontend.SMSMessageBackend)
	if b.externalRequestOpens != 0 || !ok {
		return frontend.ErrHostEventUnsupported
	}
	return inbox.ReceiveTextSMS(sender, body)
}

func (b *Backend) AcceptsSMSNotification() bool {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	source, ok := b.active.(interface{ AcceptsSMSNotification() bool })
	return b.externalRequestOpens == 0 && ok && source.AcceptsSMSNotification()
}

func (b *Backend) ReceiveHostEvent(event frontend.HostEvent) error {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	receiver, ok := b.active.(frontend.HostEventReceiver)
	if b.externalRequestOpens != 0 || !ok {
		return frontend.ErrHostEventUnsupported
	}
	return receiver.ReceiveHostEvent(event)
}
