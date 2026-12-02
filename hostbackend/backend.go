// Package hostbackend presents one frontend backend that runs both kinds of
// input this product supports: an application title on the application
// machine, and a whole handset on the system machine.
//
// The two machines are separate implementations with separate adapters, and
// deliberately so - an application title is not a phone. But that is an
// implementation boundary, not something a person opening a file should have
// to know about, and a shell that can only reach one of them turns its own
// firmware menu entry into a button that always fails. This routes an open
// request to the adapter that owns it and forwards the rest of the frontend
// contract to whichever one holds the current input.
package hostbackend

import (
	"context"
	"errors"
	"sync"
	"time"

	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-emu/integration"
	"github.com/mirusu400/aram-emu/systemintegration"
	"github.com/mirusu400/aram-frontend/frontend"
)

var errToolActionUnsupported = errors.New("this machine does not implement tool actions")

// Options configures the whole-phone half. The application half keeps the
// product defaults it has always had.
type Options struct {
	Factory aramcore.Factory
	System  systemintegration.Options
}

type externalRequestSource struct {
	firmware bool
	sequence uint64
}

type externalRequestObservation struct {
	source externalRequestSource
	target frontend.ExternalRequestBackend
}

// Backend routes between the application and whole-phone adapters. The
// application adapter is active until a firmware directory is opened, so a
// session that never touches firmware behaves exactly as it did when the
// application adapter was the only backend the product built.
type Backend struct {
	// Both halves are held behind the frontend contract rather than as their
	// concrete adapters: routing is the only thing this type decides, and a
	// test can then check where a request went without building a machine.
	application frontend.Backend
	system      frontend.Backend
	active      frontend.Backend

	// The shell configures audio, font, and CPU once at startup against
	// whichever backend it was given. Remembering them here lets a switch
	// re-apply the same choices to the adapter that becomes active, instead
	// of dropping them silently at the boundary.
	audio   *frontend.AudioSettings
	font    *frontend.FontSettings
	cpu     *frontend.CPUSettings
	display *frontend.DisplaySettings
	openMu  sync.Mutex

	// External requests are read and acknowledged in separate frontend ticks.
	// Remap each adapter-owned sequence to a host token and remember its source
	// so an input-kind switch cannot send the acknowledgement to the new adapter.
	// Also serializes active-adapter changes with external-request snapshots.
	externalRequestMu           sync.Mutex
	activeFirmware              bool
	externalRequestOpens        int
	nextExternalRequestSequence uint64
	externalRequestTokens       map[externalRequestSource]uint64
	externalRequestObservations map[uint64]externalRequestObservation
}

func NewBackend(options Options) *Backend {
	return newBackend(
		integration.NewBackend(options.Factory),
		systemintegration.NewBackend(options.System),
	)
}

func newBackend(application, system frontend.Backend) *Backend {
	return &Backend{
		application:                 application,
		system:                      system,
		active:                      application,
		externalRequestTokens:       make(map[externalRequestSource]uint64),
		externalRequestObservations: make(map[uint64]externalRequestObservation),
	}
}

// SupportsFirmware reports the capability the shell uses to decide whether to
// offer its firmware command.
func (b *Backend) SupportsFirmware() bool { return true }

func (b *Backend) adapterFor(firmware bool) frontend.Backend {
	if firmware {
		return b.system
	}
	return b.application
}

// selectAdapter makes the adapter that owns this request the active one. The
// outgoing adapter is closed rather than left holding an input: Close releases
// the current input without ending the backend, and for the whole-phone
// adapter it is also what commits the writable NAND.
func (b *Backend) selectAdapter(firmware bool) (frontend.Backend, error) {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	next := b.adapterFor(firmware)
	if next == b.active {
		return next, nil
	}
	if err := b.active.Close(); err != nil {
		return nil, err
	}
	b.active = next
	b.activeFirmware = firmware
	b.applyRememberedSettings()
	return next, nil
}

func (b *Backend) applyRememberedSettings() {
	if b.audio != nil {
		if target, ok := b.active.(frontend.AudioBackend); ok {
			_ = target.ConfigureAudio(*b.audio)
		}
	}
	if b.font != nil {
		if target, ok := b.active.(frontend.FontBackend); ok {
			_ = target.ConfigureFont(*b.font)
		}
	}
	if b.cpu != nil {
		if target, ok := b.active.(frontend.CPUBackendSelector); ok {
			_ = target.ConfigureCPU(*b.cpu)
		}
	}
	if b.display != nil {
		if target, ok := b.active.(frontend.DisplayConfigurator); ok {
			_ = target.ConfigureDisplay(*b.display)
		}
	}
}

func (b *Backend) Open(
	ctx context.Context,
	request frontend.OpenRequest,
) (frontend.InputInfo, error) {
	b.openMu.Lock()
	defer b.openMu.Unlock()
	b.beginExternalRequestOpen(request.Firmware)
	defer b.finishExternalRequestOpen()
	target, err := b.selectAdapter(request.Firmware)
	if err != nil {
		return frontend.InputInfo{}, err
	}
	return target.Open(ctx, request)
}

func (b *Backend) OpenWithProgress(
	ctx context.Context,
	request frontend.OpenRequest,
	progress func(frontend.OpenStage),
) (frontend.InputInfo, error) {
	b.openMu.Lock()
	defer b.openMu.Unlock()
	b.beginExternalRequestOpen(request.Firmware)
	defer b.finishExternalRequestOpen()
	target, err := b.selectAdapter(request.Firmware)
	if err != nil {
		return frontend.InputInfo{}, err
	}
	var info frontend.InputInfo
	if opener, ok := target.(frontend.OpenProgressBackend); ok {
		info, err = opener.OpenWithProgress(ctx, request, progress)
	} else {
		info, err = target.Open(ctx, request)
	}
	return info, err
}

// beginExternalRequestOpen invalidates tokens from the adapter an Open attempt
// may replace. Backends can tear down or partially replace a machine before
// returning an error, so retaining tokens on failure could let an old host token
// acknowledge a new outbox entry whose source sequence was reused.
func (b *Backend) beginExternalRequestOpen(firmware bool) {
	b.externalRequestMu.Lock()
	b.invalidateExternalRequestTokensLocked(firmware)
	b.externalRequestOpens++
	b.externalRequestMu.Unlock()
}

// finishExternalRequestOpen re-enables snapshots and acknowledgements after the
// adapter has finished publishing either its replacement machine or its error.
func (b *Backend) finishExternalRequestOpen() {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	b.externalRequestOpens--
}

func (b *Backend) invalidateExternalRequestTokensLocked(firmware bool) {
	for source, token := range b.externalRequestTokens {
		if source.firmware == firmware {
			delete(b.externalRequestTokens, source)
			delete(b.externalRequestObservations, token)
		}
	}
}

func (b *Backend) State() frontend.BackendState { return b.active.State() }

func (b *Backend) Supports(command frontend.BackendCommand) bool {
	return b.active.Supports(command)
}

func (b *Backend) Execute(ctx context.Context, command frontend.BackendCommand) error {
	return b.active.Execute(ctx, command)
}

// Close releases the current input. The frontend uses it both to close a title
// and to shut down, so it does not change which adapter is active: the next
// open picks that again from the request.
func (b *Backend) Close() error {
	b.openMu.Lock()
	defer b.openMu.Unlock()

	b.externalRequestMu.Lock()
	target := b.active
	firmware := b.activeFirmware
	b.invalidateExternalRequestTokensLocked(firmware)
	b.externalRequestOpens++
	b.externalRequestMu.Unlock()
	defer b.finishExternalRequestOpen()
	return target.Close()
}

func (b *Backend) Capability(command frontend.BackendCommand) frontend.Capability {
	if target, ok := b.active.(frontend.CapabilityBackend); ok {
		return target.Capability(command)
	}
	if b.active.Supports(command) {
		return frontend.Capability{Supported: true}
	}
	return frontend.Capability{}
}

func (b *Backend) ExecuteCommand(ctx context.Context, request frontend.CommandRequest) error {
	if target, ok := b.active.(frontend.CommandBackend); ok {
		return target.ExecuteCommand(ctx, request)
	}
	return b.active.Execute(ctx, request.Command)
}

func (b *Backend) VideoFrame() frontend.VideoFrame {
	if target, ok := b.active.(frontend.VideoBackend); ok {
		return target.VideoFrame()
	}
	return frontend.VideoFrame{}
}

func (b *Backend) OfflineSIM() (bool, bool) {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	if reader, ok := b.active.(frontend.OfflineSIMBackend); ok {
		return reader.OfflineSIM()
	}
	return false, false
}

func (b *Backend) RestartWithOfflineSIM(ctx context.Context, inserted bool) error {
	b.openMu.Lock()
	defer b.openMu.Unlock()
	if reader, ok := b.active.(frontend.OfflineSIMBackend); ok {
		return reader.RestartWithOfflineSIM(ctx, inserted)
	}
	return errors.New("active machine has no offline SIM reader")
}

func (b *Backend) Haptics() frontend.HapticsState {
	if target, ok := b.active.(frontend.HapticsBackend); ok {
		return target.Haptics()
	}
	return frontend.HapticsState{}
}

// Icon forwards to the application adapter rather than the active one: a
// launcher icon is path-keyed metadata requested before any title or firmware
// is open, so it must not depend on which machine is currently active.
func (b *Backend) Icon(path string) ([]byte, error) {
	if target, ok := b.application.(frontend.IconBackend); ok {
		return target.Icon(path)
	}
	return nil, errors.New("icon unavailable on this backend")
}

func (b *Backend) RunFrame(ctx context.Context) error {
	if target, ok := b.active.(frontend.FrameBackend); ok {
		return target.RunFrame(ctx)
	}
	return nil
}

// FrameQuantum preserves the active machine's guest-time pacing contract.
// Audio production follows guest time, so dropping this optional interface at
// the router would starve a 16 ms machine paced at the shell's 60 Hz fallback.
func (b *Backend) FrameQuantum() time.Duration {
	if target, ok := b.active.(frontend.FrameQuantumBackend); ok {
		if quantum := target.FrameQuantum(); quantum > 0 {
			return quantum
		}
	}
	return time.Second / 60
}

func (b *Backend) QueueInput(event frontend.InputEvent) error {
	if target, ok := b.active.(frontend.InputBackend); ok {
		return target.QueueInput(event)
	}
	return nil
}

func (b *Backend) ExternalRequests() []frontend.ExternalRequest {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	if b.externalRequestOpens != 0 {
		return nil
	}
	if target, ok := b.active.(frontend.ExternalRequestBackend); ok {
		requests := target.ExternalRequests()
		if b.externalRequestTokens == nil {
			b.externalRequestTokens = make(map[externalRequestSource]uint64)
		}
		if b.externalRequestObservations == nil {
			b.externalRequestObservations = make(map[uint64]externalRequestObservation)
		}
		b.pruneExternalRequestTokensLocked(b.activeFirmware, requests)
		result := make([]frontend.ExternalRequest, len(requests))
		for index, request := range requests {
			result[index] = request
			result[index].Data = append([]byte(nil), request.Data...)
			source := externalRequestSource{
				firmware: b.activeFirmware,
				sequence: request.Sequence,
			}
			token, exists := b.externalRequestTokens[source]
			if !exists {
				token = b.nextExternalRequestToken()
				b.externalRequestTokens[source] = token
				b.externalRequestObservations[token] = externalRequestObservation{
					source: source,
					target: target,
				}
			}
			result[index].Sequence = token
		}
		return result
	}
	return nil
}

func (b *Backend) ClearExternalRequests(through uint64) {
	b.externalRequestMu.Lock()
	defer b.externalRequestMu.Unlock()
	if b.externalRequestOpens != 0 {
		return
	}
	observation, ok := b.externalRequestObservations[through]
	if !ok {
		return
	}
	observation.target.ClearExternalRequests(observation.source.sequence)
	b.pruneExternalRequestTokensLocked(
		observation.source.firmware,
		observation.target.ExternalRequests(),
	)
}

func (b *Backend) pruneExternalRequestTokensLocked(
	firmware bool,
	requests []frontend.ExternalRequest,
) {
	live := make(map[uint64]struct{}, len(requests))
	for _, request := range requests {
		live[request.Sequence] = struct{}{}
	}
	for source, token := range b.externalRequestTokens {
		if source.firmware != firmware {
			continue
		}
		if _, exists := live[source.sequence]; !exists {
			delete(b.externalRequestTokens, source)
			delete(b.externalRequestObservations, token)
		}
	}
}

func (b *Backend) nextExternalRequestToken() uint64 {
	for {
		b.nextExternalRequestSequence++
		if b.nextExternalRequestSequence == 0 {
			continue
		}
		if _, exists := b.externalRequestObservations[b.nextExternalRequestSequence]; !exists {
			return b.nextExternalRequestSequence
		}
	}
}

var _ frontend.ExternalRequestBackend = (*Backend)(nil)

func (b *Backend) SupportsPointer() bool {
	target, ok := b.active.(frontend.PointerBackend)
	return ok && target.SupportsPointer()
}

func (b *Backend) QueuePointer(event frontend.PointerInputEvent) error {
	target, ok := b.active.(frontend.PointerBackend)
	if !ok || !target.SupportsPointer() {
		return errors.New("loaded title does not support pointer input")
	}
	return target.QueuePointer(event)
}

// ConfigureAudio, ConfigureFont, and ConfigureCPU record the choice even when
// the active adapter cannot act on it, so switching to one that can does not
// need the shell to configure it a second time.
func (b *Backend) ConfigureAudio(settings frontend.AudioSettings) error {
	b.audio = &settings
	if target, ok := b.active.(frontend.AudioBackend); ok {
		return target.ConfigureAudio(settings)
	}
	return nil
}

func (b *Backend) ConfigureFont(settings frontend.FontSettings) error {
	b.font = &settings
	if target, ok := b.active.(frontend.FontBackend); ok {
		return target.ConfigureFont(settings)
	}
	return nil
}

func (b *Backend) ConfigureCPU(settings frontend.CPUSettings) error {
	b.cpu = &settings
	if target, ok := b.active.(frontend.CPUBackendSelector); ok {
		return target.ConfigureCPU(settings)
	}
	return nil
}

func (b *Backend) AvailableCPUBackends() []string {
	if target, ok := b.active.(frontend.CPUBackendSelector); ok {
		return target.AvailableCPUBackends()
	}
	return nil
}

// ConfigureDisplay records the experimental widescreen geometry and forwards it
// to the active adapter, remembering it across an adapter switch like the other
// Configure* settings above.
func (b *Backend) ConfigureDisplay(settings frontend.DisplaySettings) error {
	b.display = &settings
	if target, ok := b.active.(frontend.DisplayConfigurator); ok {
		return target.ConfigureDisplay(settings)
	}
	return nil
}

func (b *Backend) DrainAudio() frontend.AudioChunk {
	if target, ok := b.active.(frontend.AudioStreamBackend); ok {
		return target.DrainAudio()
	}
	return frontend.AudioChunk{}
}

func (b *Backend) ToolSnapshot(
	ctx context.Context,
	kind frontend.ToolKind,
) (frontend.ToolSnapshot, error) {
	if target, ok := b.active.(frontend.ToolBackend); ok {
		return target.ToolSnapshot(ctx, kind)
	}
	return frontend.ToolSnapshot{}, nil
}

func (b *Backend) ExecuteToolAction(
	ctx context.Context,
	request frontend.ToolRequest,
) (frontend.ToolSnapshot, error) {
	if target, ok := b.active.(frontend.ToolActionBackend); ok {
		return target.ExecuteToolAction(ctx, request)
	}
	return frontend.ToolSnapshot{}, errToolActionUnsupported
}

func (b *Backend) DebugArtifacts(ctx context.Context) ([]frontend.DebugArtifact, error) {
	if target, ok := b.active.(frontend.DebugExportBackend); ok {
		return target.DebugArtifacts(ctx)
	}
	return nil, nil
}

// ExportSaveData and ImportSaveData forward the save backup contract to the
// active adapter. The whole-phone adapter commits its NAND on Close and does
// not offer per-title save export, so a firmware session reports the capability
// as absent rather than pretending to back up.
func (b *Backend) ExportSaveData() ([]byte, error) {
	if target, ok := b.active.(frontend.SaveTransferBackend); ok {
		return target.ExportSaveData()
	}
	return nil, errors.New("this input does not support save backup")
}

func (b *Backend) ImportSaveData(data []byte) error {
	if target, ok := b.active.(frontend.SaveTransferBackend); ok {
		return target.ImportSaveData(data)
	}
	return errors.New("this input does not support save restore")
}

func (b *Backend) BackendName() string {
	if target, ok := b.active.(frontend.BackendNamer); ok {
		return target.BackendName()
	}
	return "aram"
}

// DefaultSystemOptions selects the fastest backend registered by this build.
// systemintegration resolves that portable name to native, Go-JIT, or precise
// when the firmware machine is created.
func DefaultSystemOptions() systemintegration.Options {
	return systemintegration.Options{}
}

var _ frontend.Backend = (*Backend)(nil)
var _ frontend.FirmwareBackend = (*Backend)(nil)
var _ frontend.SaveTransferBackend = (*Backend)(nil)
var _ frontend.IconBackend = (*Backend)(nil)
