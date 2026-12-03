package integration

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"time"

	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

type virtualSMSRelay interface {
	SendSMS(id, recipient string, payload []byte) error
	PeekSMS() (*protocol.SMSMessage, error)
	AckSMS(id string) error
	SMSReceiptScope() string
}

type pendingVirtualSMS struct {
	sequence uint64
	savedSMSAttempt
}

type savedSMSAttempt struct {
	ID      string `json:"id"`
	Request string `json:"request_sha256"`
}

func (p *savedSMSAttempt) validate() error {
	if p == nil {
		return nil
	}
	digest, err := hex.DecodeString(p.Request)
	if !protocol.ValidSMSID(p.ID) || err != nil || len(digest) != sha256.Size {
		return errors.New("invalid outgoing SMS state")
	}
	return nil
}

func smsRequestIdentity(r aramcore.ExternalRequest) string {
	hash := sha256.New()
	hash.Write(binary.LittleEndian.AppendUint64(nil, uint64(r.GuestNS)))
	hash.Write([]byte(r.Target))
	hash.Write([]byte{0})
	hash.Write(r.Data)
	return hex.EncodeToString(hash.Sum(nil))
}

// The core remaps host sequence tokens after loading a slot. Rebind the
// saved idempotency key only if the restored head still describes this SMS.
func (b *Backend) restoreSMSAttempt(saved *savedSMSAttempt) {
	b.pendingSMS = pendingVirtualSMS{}
	outbox, ok := b.currentMachine().(aramcore.ExternalRequestMachine)
	if !ok || saved == nil {
		return
	}
	head := outbox.ExternalRequests()
	if len(head) != 0 && head[0].Kind == aramcore.ExternalRequestSMS && smsRequestIdentity(head[0]) == saved.Request {
		b.pendingSMS = pendingVirtualSMS{sequence: head[0].Sequence, savedSMSAttempt: *saved}
	}
}

// VirtualHandsetNumber returns the identity the UI can display without starting I/O.
func (b *Backend) VirtualHandsetNumber() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if session, ok := b.smsRelay.(interface{ HandsetNumber() string }); ok {
		return session.HandsetNumber()
	}
	return ""
}

func (b *Backend) VirtualSMSRelayAvailable() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.smsRelay != nil
}

func (b *Backend) virtualSMSMachine() (aramcore.Machine, error) {
	if b.smsRelay == nil {
		return nil, errors.New("virtual SMS service is unavailable")
	}
	machine := b.currentMachine()
	if machine == nil {
		return nil, frontend.ErrHostEventUnsupported
	}
	if replay, ok := machine.(aramcore.ReplayPlaybackMachine); ok && replay.ReplayPlaybackActive() {
		return nil, errors.New("virtual SMS is unavailable during replay")
	}
	return machine, nil
}

func (b *Backend) SendVirtualSMS(sequence uint64) error {
	b.smsMu.Lock()
	defer b.smsMu.Unlock()
	request, id, err := b.outgoingVirtualSMS(sequence)
	if err != nil {
		return err
	}
	if err := b.smsRelay.SendSMS(id, request.Target, request.Data); err != nil {
		return err
	}
	b.operationMu.Lock()
	defer b.operationMu.Unlock()
	if b.pendingSMS.ID == id {
		if outbox, ok := b.currentMachine().(aramcore.ExternalRequestMachine); ok {
			if live := outbox.ExternalRequests(); len(live) != 0 && live[0].Sequence == b.pendingSMS.sequence {
				outbox.ClearExternalRequests(live[0].Sequence)
			}
		}
		b.pendingSMS = pendingVirtualSMS{}
	}
	return nil
}

func (b *Backend) outgoingVirtualSMS(sequence uint64) (aramcore.ExternalRequest, string, error) {
	b.operationMu.Lock()
	defer b.operationMu.Unlock()
	var request aramcore.ExternalRequest
	machine, err := b.virtualSMSMachine()
	if err != nil {
		return request, "", err
	}
	outbox, ok := machine.(aramcore.ExternalRequestMachine)
	if !ok {
		return request, "", frontend.ErrHostEventUnsupported
	}
	requests := outbox.ExternalRequests()
	if sequence == 0 || len(requests) == 0 || requests[0].Sequence != sequence || requests[0].Kind != aramcore.ExternalRequestSMS {
		return request, "", errors.New("the selected SMS is no longer the first outgoing request")
	}
	request = requests[0]
	if err := aramcore.ValidateSMSMessage(request.Target, request.Data); err != nil {
		return request, "", err
	}
	if b.pendingSMS.sequence != sequence {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return request, "", err
		}
		b.pendingSMS = pendingVirtualSMS{sequence: sequence, savedSMSAttempt: savedSMSAttempt{
			ID: hex.EncodeToString(id[:]), Request: smsRequestIdentity(request),
		}}
	}
	return request, b.pendingSMS.ID, nil
}

func (b *Backend) ReceiveVirtualSMS() (bool, error) {
	return b.receiveVirtualSMS(nil)
}

// pollVirtualSMS runs under operationMu at the end of a live handset frame.
// At most one worker checks the mailbox, and a slow server never holds up a frame.
func (b *Backend) pollVirtualSMS() {
	if b.smsRelay == nil || b.smsPollActive || time.Now().Before(b.nextSMSPoll) {
		return
	}
	const interval = time.Second
	b.nextSMSPoll = time.Now().Add(interval)
	if _, err := b.virtualSMSInbox(nil); err != nil {
		return
	}
	b.smsPollActive = true
	session := b.memorySession
	go func() {
		delivered, err := b.receiveVirtualSMS(&session)
		b.operationMu.Lock()
		defer b.operationMu.Unlock()
		b.smsPollActive = false
		switch {
		case delivered || b.memorySession != session:
			b.nextSMSPoll = time.Time{} // Drain a backlog on subsequent running frames.
		case err != nil:
			b.nextSMSPoll = time.Now().Add(5 * interval)
		default:
			b.nextSMSPoll = time.Now().Add(interval)
		}
	}()
}

func (b *Backend) receiveVirtualSMS(runningSession *uint64) (bool, error) {
	b.smsMu.Lock()
	defer b.smsMu.Unlock()
	b.operationMu.Lock()
	timeline := b.memorySession
	_, err := b.virtualSMSInbox(runningSession)
	b.operationMu.Unlock()
	if err != nil {
		return false, err
	}
	msg, err := b.smsRelay.PeekSMS()
	if err != nil || msg == nil {
		return false, err
	}
	if !protocol.ValidSMSID(msg.ID) {
		return false, errors.New("invalid virtual SMS receipt")
	}
	receipt := sha256.Sum256([]byte(b.smsRelay.SMSReceiptScope() + "\x00" + msg.Sender + "\x00" + msg.ID))
	if err := b.deliverVirtualSMS(timeline, runningSession, receipt, msg); err != nil {
		return false, err
	}
	if err := b.smsRelay.AckSMS(msg.ID); err != nil {
		return false, err
	}
	return true, nil
}

// Keep replacement, reset and state load serialized with injection. A slow
// network request does not block guest frames or transfer mail to a new title.
func (b *Backend) deliverVirtualSMS(timeline uint64, runningSession *uint64, receipt [32]byte, msg *protocol.SMSMessage) error {
	b.operationMu.Lock()
	defer b.operationMu.Unlock()
	if b.memorySession != timeline {
		return errors.New("the active game changed before SMS delivery")
	}
	inbox, err := b.virtualSMSInbox(runningSession)
	if err != nil {
		return err
	}
	return inbox.ReceiveSMSWithReceipt(receipt, msg.Sender, msg.Payload)
}

func (b *Backend) virtualSMSInbox(runningSession *uint64) (aramcore.VirtualSMSInbox, error) {
	if runningSession != nil && (*runningSession != b.memorySession || !b.runningRequested()) {
		return nil, errors.New("the game is no longer running in this session")
	}
	machine, err := b.virtualSMSMachine()
	if err != nil {
		return nil, err
	}
	inbox, ok := machine.(aramcore.VirtualSMSInbox)
	if !ok || !inbox.AcceptsSMSMessage() {
		return nil, frontend.ErrHostEventUnsupported
	}
	return inbox, nil
}

var _ frontend.VirtualSMSRelayBackend = (*Backend)(nil)
