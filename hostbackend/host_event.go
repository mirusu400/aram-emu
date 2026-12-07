package hostbackend

import "github.com/mirusu400/aram-frontend/frontend"

// VirtualHandsetNumber belongs to the application network session, which exists
// independently of the currently loaded application or firmware.
func (b *Backend) VirtualHandsetNumber() string {
	if handset, ok := b.application.(frontend.VirtualHandsetNumberBackend); ok {
		return handset.VirtualHandsetNumber()
	}
	return ""
}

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

func (b *Backend) VirtualSMSRelayAvailable() bool {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	relay, ok := b.active.(frontend.VirtualSMSRelayBackend)
	return b.externalRequestOpens == 0 && ok && relay.VirtualSMSRelayAvailable()
}

func (b *Backend) SendVirtualSMS(sequence uint64) error {
	b.openMu.Lock()
	defer b.openMu.Unlock()
	b.externalRequestMu.Lock()
	observed, found := b.externalRequestObservations[sequence]
	relay, ok := b.active.(frontend.VirtualSMSRelayBackend)
	current := found && observed.source.firmware == b.activeFirmware && b.externalRequestOpens == 0
	b.externalRequestMu.Unlock()
	if !ok || !current {
		return frontend.ErrHostEventUnsupported
	}
	if err := relay.SendVirtualSMS(observed.source.sequence); err != nil {
		return err
	}
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	b.pruneExternalRequestTokensLocked(observed.source.firmware, observed.target.ExternalRequests())
	return nil
}

func (b *Backend) ReceiveVirtualSMS() (bool, error) {
	b.openMu.Lock()
	defer b.openMu.Unlock()
	b.externalRequestMu.Lock()
	relay, ok := b.active.(frontend.VirtualSMSRelayBackend)
	b.externalRequestMu.Unlock()
	if !ok {
		return false, frontend.ErrHostEventUnsupported
	}
	return relay.ReceiveVirtualSMS()
}

func (b *Backend) OpenGameRanking(sequence uint64) (frontend.GameRankingPage, error) {
	b.openMu.Lock()
	defer b.openMu.Unlock()
	b.externalRequestMu.Lock()
	observed, found := b.externalRequestObservations[sequence]
	ranking, ok := b.active.(frontend.GameRankingBackend)
	current := found && observed.source.firmware == b.activeFirmware && b.externalRequestOpens == 0
	b.externalRequestMu.Unlock()
	if !current || !ok {
		return frontend.GameRankingPage{}, frontend.ErrHostEventUnsupported
	}
	page, err := ranking.OpenGameRanking(observed.source.sequence)
	if err == nil {
		b.externalRequestMu.Lock()
		b.pruneExternalRequestTokensLocked(observed.source.firmware, observed.target.ExternalRequests())
		b.externalRequestMu.Unlock()
	}
	return page, err
}
