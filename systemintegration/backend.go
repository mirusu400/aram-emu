// Package systemintegration adapts aram-core whole-phone machines to the
// shared aram-frontend backend contract. It lives in aram-emu so neither the
// headless core nor the reusable frontend needs to know about the other.
package systemintegration

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-core/cpu"
	"github.com/mirusu400/aram-core/firmwareset"
	"github.com/mirusu400/aram-core/systemmachine"
	"github.com/mirusu400/aram-emu/internal/savefile"
	"github.com/mirusu400/aram-frontend/frontend"
)

const (
	DefaultInstructionsPerFrame     = uint64(1_000_000)
	DefaultMinimumInputInstructions = uint64(7_000_000)
	mediaSchemaVersion              = uint32(1)
	// Schema 2 adds the secondary NAND main area and the OneNAND spare area.
	// It is written only for boards that have either, so media of every
	// other board stays byte-identical to schema 1.
	mediaExtendedSchemaVersion = uint32(2)
	maxMediaBuildIDBytes       = uint32(4 * 1024)
	maxMediaSectionBytes       = uint64(2 << 30)
)

var mediaMagic = []byte("ARAMSYSMEDIA\x00")

type systemMachine interface {
	Identity() systemmachine.Identity
	Position() systemmachine.Position
	Controls() []string
	Run(context.Context, uint64) cpu.Result
	Stop() error
	SetKey(string, bool) error
	SetTouch(x, y int, pressed bool) error
	Framebuffer() image.Image
	FrameSHA256() string
	PowerCycle() error
	SaveMedia() (systemmachine.MediaState, error)
	LoadMedia(systemmachine.MediaState) error
	Close() error
}

type machineFactory func(firmwareset.Set, systemmachine.Options) (systemMachine, error)

// Options controls host integration policy rather than emulated hardware.
// MinimumInputInstructions prevents a normal host click from disappearing
// between the much slower guest keypad scans. MediaRoot is primarily useful
// to portable packages and tests; an empty root uses the operating system's
// per-user configuration directory.
type Options struct {
	InstructionsPerFrame     uint64
	MinimumInputInstructions uint64
	// CPUBackend names a registered core backend. Empty selects "fastest",
	// which resolves portably to native, Go-JIT, or precise for this build.
	CPUBackend string
	// CPUBackendMode is the legacy portable-tier selector. It remains for
	// callers compiled against the older API; CPUBackend takes precedence.
	CPUBackendMode          systemmachine.CPUBackendMode
	MediaRoot               string
	DisableMediaPersistence bool

	newMachine machineFactory
}

// Backend presents a synchronous whole-phone machine through the frontend's
// asynchronous frame scheduler. All guest execution and lifecycle operations
// are serialized without blocking frame reads on the UI thread.
type Backend struct {
	operationMu sync.Mutex
	mu          sync.RWMutex

	options             Options
	machine             systemMachine
	firmwareFiles       []*os.File
	input               frontend.InputInfo
	audio               frontend.AudioSettings
	state               frontend.BackendState
	contentID           string
	mediaWarning        string
	mediaRestoreFailed  bool
	mediaRestorePending bool
	controls            map[string]bool
	frameHash           string
	frameSequence       uint64
	inputSources        map[string]string
	inputHolds          map[string]inputHold
	touch               bool
	pointer             pointerHold
}

// pointerHold tracks the one touch contact a resistive panel reports. Like a
// key, a tap is kept down for the minimum guest duration so a fast host click
// cannot fall between two panel scans.
type pointerHold struct {
	x, y           int
	pressed        bool
	releaseAfter   uint64
	releasePending bool
}

type inputHold struct {
	sources        int
	releaseAfter   uint64
	releasePending bool
}

func NewBackend(options Options) *Backend {
	if options.InstructionsPerFrame == 0 {
		options.InstructionsPerFrame = DefaultInstructionsPerFrame
	}
	if options.MinimumInputInstructions == 0 {
		options.MinimumInputInstructions = DefaultMinimumInputInstructions
	}
	if options.CPUBackend == "" && options.CPUBackendMode == "" {
		options.CPUBackend = application.FastestBackend
	}
	if options.newMachine == nil {
		options.newMachine = func(set firmwareset.Set, options systemmachine.Options) (systemMachine, error) {
			return systemmachine.New(set, options)
		}
	}
	return &Backend{
		options:      options,
		state:        frontend.StateEmpty,
		inputSources: make(map[string]string),
		inputHolds:   make(map[string]inputHold),
	}
}

func (backend *Backend) BackendName() string { return "aram-core system machine" }

func (backend *Backend) Open(
	ctx context.Context,
	request frontend.OpenRequest,
) (frontend.InputInfo, error) {
	return backend.OpenWithProgress(ctx, request, nil)
}

func (backend *Backend) OpenWithProgress(
	ctx context.Context,
	request frontend.OpenRequest,
	progress func(frontend.OpenStage),
) (frontend.InputInfo, error) {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()

	if progress != nil {
		progress(frontend.OpenStageInspecting)
	}
	set, files, info, contentID, err := inspectFirmwareDirectory(request)
	if err != nil {
		return info, systemBackendError(frontend.FailureMalformedInput, err)
	}
	closeFiles := func() {
		for _, file := range files {
			_ = file.Close()
		}
	}
	if progress != nil {
		progress(frontend.OpenStageLoading)
	}
	machine, err := backend.openFirmwareMachine(ctx, set, info.Format)
	if err != nil {
		closeFiles()
		kind := frontend.FailureUnsupportedProfile
		if errors.Is(err, systemmachine.ErrUnsupportedBackend) {
			kind = frontend.FailureBackendUnavailable
		}
		return info, systemBackendError(kind, err)
	}
	identity := machine.Identity()
	info.ProfileID = identity.FirmwareBuildID
	if oldMachine := backend.currentMachine(); oldMachine != nil {
		if err := backend.persistCurrentMedia(oldMachine); err != nil {
			_ = machine.Close()
			closeFiles()
			return info, systemBackendError(frontend.FailureUnknown, fmt.Errorf("save current phone media before replacement: %w", err))
		}
	}

	mediaWarning := ""
	mediaRestoreFailed, mediaRestorePending := false, false
	if !backend.options.DisableMediaPersistence {
		if preserveExisting, restoreErr := backend.restoreMedia(machine, contentID); restoreErr != nil {
			// A stale or interrupted local media file must not make the immutable
			// firmware unbootable. Keep the fresh machine and report the warning
			// through the compatibility panel.
			mediaRestoreFailed = preserveExisting
			mediaRestorePending = !preserveExisting
			mediaWarning = restoreErr.Error()
			if preserveExisting {
				mediaWarning += "; existing media is preserved and this session will not overwrite it"
			} else {
				mediaWarning += "; media storage will be retried when saving"
			}
		}
	}
	controls := make(map[string]bool)
	for _, control := range machine.Controls() {
		controls[control] = true
	}
	// Releasing an idle panel changes nothing, so it doubles as the question
	// "does this board have a touch panel at all".
	touch := !errors.Is(machine.SetTouch(0, 0, false), systemmachine.ErrUnsupportedControl)

	backend.mu.Lock()
	oldMachine := backend.machine
	oldFiles := backend.firmwareFiles
	backend.machine = machine
	backend.firmwareFiles = files
	backend.input = info
	backend.state = frontend.StateReady
	backend.contentID = contentID
	backend.mediaWarning = mediaWarning
	backend.mediaRestoreFailed = mediaRestoreFailed
	backend.mediaRestorePending = mediaRestorePending
	backend.controls = controls
	backend.touch = touch
	backend.frameHash = ""
	backend.frameSequence = 0
	backend.resetInputState()
	backend.mu.Unlock()

	if oldMachine != nil {
		_ = oldMachine.Close()
	}
	for _, file := range oldFiles {
		_ = file.Close()
	}
	return info, nil
}

func (backend *Backend) openFirmwareMachine(ctx context.Context, set firmwareset.Set, format string) (systemMachine, error) {
	if format == compalFirmwareFormat || format == c215FirmwareFormat || format == v60sFirmwareFormat {
		name := backend.options.CPUBackend
		if name == "" {
			name = string(backend.options.CPUBackendMode)
		}
		switch name {
		case "", application.FastestBackend, application.PreciseBackend, "portable":
			switch format {
			case c215FirmwareFormat:
				return newC215Machine(ctx, set)
			case v60sFirmwareFormat:
				return newV60sMachine(ctx, set)
			default:
				return newCompalMachine(ctx, set)
			}
		default:
			return nil, fmt.Errorf("%w: Motorola firmware requires the ARMv4T precise interpreter (select fastest or precise)", systemmachine.ErrUnsupportedBackend)
		}
	}
	backend.mu.RLock()
	outputChannels := backend.audio.OutputChannels
	backend.mu.RUnlock()
	machineOptions := systemmachine.Options{
		BackendMode:    backend.options.CPUBackendMode,
		OutputChannels: outputChannels,
	}
	if backend.options.CPUBackend != "" {
		newCPU, resolveErr := application.ResolveCPUBackend(
			concreteSystemCPUBackend(backend.options.CPUBackend),
		)
		if resolveErr != nil {
			return nil, fmt.Errorf("%w: %v", systemmachine.ErrUnsupportedBackend, resolveErr)
		}
		machineOptions.BackendMode = ""
		machineOptions.Backend = newCPU()
	}
	machine, err := backend.options.newMachine(set, machineOptions)
	if err != nil && machineOptions.Backend != nil {
		_ = machineOptions.Backend.Close()
	}
	return machine, err
}

// ConfigureAudio stores the guest mixer channel layout for the next firmware
// machine. Host-only volume, mute, latency, and filters remain owned by the
// reusable frontend audio output.
func (backend *Backend) ConfigureAudio(settings frontend.AudioSettings) error {
	if settings.OutputChannels != 0 && settings.OutputChannels != 1 && settings.OutputChannels != 2 {
		return fmt.Errorf("invalid audio output channel count %d", settings.OutputChannels)
	}
	backend.mu.Lock()
	backend.audio = settings
	backend.mu.Unlock()
	return nil
}

// ConfigureCPU stores a registered backend for the next firmware machine.
// The host router replays this setting when switching from application mode,
// so one frontend CPU choice now applies to both product modes.
func (backend *Backend) ConfigureCPU(settings frontend.CPUSettings) error {
	name := settings.Name
	if name == "" {
		name = application.FastestBackend
	}
	if _, err := application.ResolveCPUBackend(concreteSystemCPUBackend(name)); err != nil {
		return err
	}
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	backend.mu.Lock()
	backend.options.CPUBackend = name
	backend.options.CPUBackendMode = ""
	backend.mu.Unlock()
	return nil
}

func (backend *Backend) AvailableCPUBackends() []string {
	return application.CPUBackendNames()
}

var _ frontend.CPUBackendSelector = (*Backend)(nil)

func inspectFirmwareDirectory(
	request frontend.OpenRequest,
) (firmwareset.Set, []*os.File, frontend.InputInfo, string, error) {
	name := request.DisplayName
	if name == "" && request.Path != "" {
		name = filepath.Base(filepath.Clean(request.Path))
	}
	info := frontend.InputInfo{DisplayName: name, Format: "firmware-directory"}
	if request.Path == "" {
		return firmwareset.Set{}, nil, info, "", errors.New("no firmware directory was selected")
	}
	directory, err := os.Stat(request.Path)
	if err != nil {
		return firmwareset.Set{}, nil, info, "", err
	}
	if !directory.IsDir() {
		return firmwareset.Set{}, nil, info, "", errors.New("system firmware input must be an extracted directory")
	}
	entries, err := os.ReadDir(request.Path)
	if err != nil {
		return firmwareset.Set{}, nil, info, "", err
	}
	var files []*os.File
	var sources []firmwareset.Source
	closeFiles := func() {
		for _, file := range files {
			_ = file.Close()
		}
	}
	for _, entry := range entries {
		format := firmwarePieceFormat(filepath.Ext(entry.Name()))
		if entry.IsDir() || format == "" {
			continue
		}
		file, openErr := os.Open(filepath.Join(request.Path, entry.Name()))
		if openErr != nil {
			closeFiles()
			return firmwareset.Set{}, nil, info, "", openErr
		}
		if format == motorolaBinaryFormat {
			format = identifyMotorolaBinary(file)
			if format == "" {
				file.Close()
				continue
			}
		}
		if len(files) > 0 && info.Format != format {
			file.Close()
			closeFiles()
			return firmwareset.Set{}, nil, info, "", errors.New("select an extracted directory containing one handset firmware set")
		}
		info.Format = format
		fileInfo, statErr := file.Stat()
		if statErr != nil {
			_ = file.Close()
			closeFiles()
			return firmwareset.Set{}, nil, info, "", statErr
		}
		files = append(files, file)
		sources = append(sources, firmwareset.Source{ReaderAt: file, Size: fileInfo.Size()})
	}
	if len(sources) == 0 {
		closeFiles()
		return firmwareset.Set{}, nil, info, "", errors.New(
			"directory has no supported Samsung (.wbt, .wbin, .dat, .fnt) or Motorola (.m0, .mot, .bin) firmware pieces",
		)
	}
	set, err := firmwareset.NewSet(sources)
	if err != nil {
		closeFiles()
		return firmwareset.Set{}, nil, info, "", err
	}
	contentID := firmwareContentID(set)
	info.Size = set.TotalSize()
	info.SHA256 = contentID
	return set, files, info, contentID, nil
}

const compalFirmwareFormat = "Motorola Compal S-record firmware set"
const motorolaBinaryFormat = "Motorola binary"
const v60sFirmwareFormat = "Motorola V60s flat firmware"
const c215FirmwareFormat = "Motorola C215 flat firmware"

func firmwarePieceFormat(extension string) string {
	switch strings.ToLower(extension) {
	case ".wbt", ".wbin", ".dat", ".fnt":
		return "Samsung system firmware set"
	case ".m0", ".mot":
		return compalFirmwareFormat
	case ".bin":
		return motorolaBinaryFormat
	default:
		return ""
	}
}

// This prefix selects the loader. Each loader verifies the complete build digest.
func identifyMotorolaBinary(reader io.ReaderAt) string {
	var header [36]byte
	if _, err := reader.ReadAt(header[:], 0); err != nil {
		return ""
	}
	if string(header[32:]) == "QCOM" {
		return c215FirmwareFormat
	}
	if binary.LittleEndian.Uint32(header[:4]) == 0xea000047 &&
		binary.LittleEndian.Uint32(header[4:8]) == 0xe59ff044 &&
		binary.LittleEndian.Uint32(header[28:32]) == 0xe59ff040 {
		return v60sFirmwareFormat
	}
	return ""
}

// firmwareContentID is independent of host paths and piece names. Sorting the
// verified piece facts also makes renaming files leave persistence identity
// unchanged.
func firmwareContentID(set firmwareset.Set) string {
	pieces := append([]firmwareset.PieceManifest(nil), set.Manifest().Pieces...)
	sort.Slice(pieces, func(left, right int) bool {
		if pieces[left].SHA256 != pieces[right].SHA256 {
			return pieces[left].SHA256 < pieces[right].SHA256
		}
		return pieces[left].Size < pieces[right].Size
	})
	hash := sha256.New()
	_, _ = io.WriteString(hash, firmwareset.ManifestSchema)
	var scalar [8]byte
	binary.LittleEndian.PutUint64(scalar[:], uint64(len(pieces)))
	_, _ = hash.Write(scalar[:])
	for _, piece := range pieces {
		binary.LittleEndian.PutUint64(scalar[:], uint64(piece.Size))
		_, _ = hash.Write(scalar[:])
		_, _ = io.WriteString(hash, piece.SHA256)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func (backend *Backend) State() frontend.BackendState {
	backend.mu.RLock()
	defer backend.mu.RUnlock()
	return backend.state
}

func (backend *Backend) Supports(command frontend.BackendCommand) bool {
	return backend.Capability(command).Supported
}

func (backend *Backend) Capability(command frontend.BackendCommand) frontend.Capability {
	state := backend.State()
	supported := false
	switch command {
	case frontend.CommandStart:
		supported = state == frontend.StateReady || state == frontend.StatePaused || state == frontend.StateStopped
	case frontend.CommandPauseResume:
		supported = state == frontend.StateRunning || state == frontend.StatePaused
	case frontend.CommandStop:
		supported = state == frontend.StateRunning || state == frontend.StatePaused
	case frontend.CommandReset:
		supported = state != frontend.StateEmpty && state != frontend.StateFaulted
	case frontend.CommandFrame:
		supported = state == frontend.StateReady || state == frontend.StatePaused
	case frontend.CommandFastForward:
		return frontend.Capability{Reason: "Whole-phone fast-forward is not calibrated yet"}
	case frontend.CommandLoadState, frontend.CommandSaveState:
		return frontend.Capability{Reason: "Whole-phone save states are not exposed by this adapter yet"}
	case frontend.CommandRewind:
		return frontend.Capability{Reason: "Whole-phone rewind history is not implemented yet"}
	default:
		return frontend.Capability{Reason: "Unknown backend command"}
	}
	if !supported {
		return frontend.Capability{Reason: fmt.Sprintf("%s is unavailable while the machine is %s", command, state)}
	}
	return frontend.Capability{Supported: true}
}

func (backend *Backend) Execute(ctx context.Context, command frontend.BackendCommand) error {
	return backend.ExecuteCommand(ctx, frontend.CommandRequest{Command: command, Speed: 1})
}

func (backend *Backend) ExecuteCommand(
	_ context.Context,
	request frontend.CommandRequest,
) error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	if capability := backend.Capability(request.Command); !capability.Supported {
		return errors.New(capability.Reason)
	}
	machine := backend.currentMachine()
	if machine == nil {
		return systemBackendError(frontend.FailureBackendUnavailable, errors.New("no system machine is loaded"))
	}

	var err error
	switch request.Command {
	case frontend.CommandStart:
		backend.setState(frontend.StateRunning)
	case frontend.CommandPauseResume:
		if backend.State() == frontend.StateRunning {
			backend.setState(frontend.StatePaused)
		} else {
			backend.setState(frontend.StateRunning)
		}
	case frontend.CommandStop:
		err = machine.Stop()
		if err == nil {
			backend.setState(frontend.StateStopped)
			err = backend.persistCurrentMedia(machine)
		}
	case frontend.CommandReset:
		err = machine.PowerCycle()
		if err == nil {
			backend.resetInputState()
			backend.setState(frontend.StateReady)
			backend.resetFrameIdentity()
		}
	case frontend.CommandFrame:
		err = backend.runMachineFrame(machine)
	}
	if err != nil {
		backend.setState(frontend.StateFaulted)
		return systemBackendError(frontend.FailureGuestFaulted, err)
	}
	return nil
}

func (backend *Backend) RunFrame(ctx context.Context) error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	if backend.State() != frontend.StateRunning {
		return nil
	}
	machine := backend.currentMachine()
	if machine == nil {
		backend.setState(frontend.StateEmpty)
		return systemBackendError(frontend.FailureBackendUnavailable, errors.New("no system machine is loaded"))
	}
	if err := backend.runMachineFrameContext(ctx, machine); err != nil {
		backend.setState(frontend.StateFaulted)
		return systemBackendError(frontend.FailureGuestFaulted, err)
	}
	return nil
}

func (backend *Backend) runMachineFrame(machine systemMachine) error {
	return backend.runMachineFrameContext(context.Background(), machine)
}

func (backend *Backend) runMachineFrameContext(ctx context.Context, machine systemMachine) error {
	result := machine.Run(ctx, backend.options.InstructionsPerFrame)
	if result.Err != nil {
		return result.Err
	}
	if err := backend.flushInputReleases(machine); err != nil {
		return err
	}
	switch result.Reason {
	case cpu.StopBudget:
		return nil
	case cpu.StopRequested, cpu.StopExited:
		backend.setState(frontend.StateStopped)
		return nil
	case cpu.StopBreakpoint, cpu.StopExecutionTrap:
		backend.setState(frontend.StatePaused)
		return nil
	default:
		return fmt.Errorf("whole-phone CPU stopped unexpectedly at PC 0x%08x (reason %d)", result.PC, result.Reason)
	}
}

func (backend *Backend) VideoFrame() frontend.VideoFrame {
	machine := backend.currentMachine()
	if machine == nil {
		return frontend.VideoFrame{}
	}
	frame := machine.Framebuffer()
	if frame == nil || frame.Bounds().Dx() <= 0 || frame.Bounds().Dy() <= 0 {
		return frontend.VideoFrame{}
	}
	hash := machine.FrameSHA256()
	backend.mu.Lock()
	if backend.frameSequence == 0 || hash != backend.frameHash {
		backend.frameSequence++
		backend.frameHash = hash
	}
	sequence := backend.frameSequence
	backend.mu.Unlock()
	return frontend.VideoFrame{Image: frame, Sequence: sequence}
}

func (backend *Backend) QueueInput(event frontend.InputEvent) error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()

	machine := backend.currentMachine()
	if machine == nil {
		return systemBackendError(frontend.FailureBackendUnavailable, errors.New("no system machine is loaded"))
	}
	backend.mu.RLock()
	control, supported := resolveSystemControl(event.Control, backend.controls)
	backend.mu.RUnlock()
	if !supported {
		return fmt.Errorf("firmware board profile does not expose control %q yet", event.Control)
	}
	if event.Pressed {
		if _, alreadyPressed := backend.inputSources[event.Control]; alreadyPressed {
			return nil
		}
		hold := backend.inputHolds[control]
		if hold.sources == 0 {
			if err := machine.SetKey(control, true); err != nil {
				return systemBackendError(frontend.FailureUnknown, err)
			}
		}
		hold.sources++
		hold.releasePending = false
		releaseAfter := addSaturating(
			inputTicks(machine),
			backend.options.MinimumInputInstructions,
		)
		if releaseAfter > hold.releaseAfter {
			hold.releaseAfter = releaseAfter
		}
		backend.inputSources[event.Control] = control
		backend.inputHolds[control] = hold
		return nil
	}

	pressedControl, wasPressed := backend.inputSources[event.Control]
	if !wasPressed {
		return nil
	}
	delete(backend.inputSources, event.Control)
	hold := backend.inputHolds[pressedControl]
	if hold.sources > 0 {
		hold.sources--
	}
	if hold.sources > 0 {
		backend.inputHolds[pressedControl] = hold
		return nil
	}
	if inputTicks(machine) < hold.releaseAfter {
		hold.releasePending = true
		backend.inputHolds[pressedControl] = hold
		return nil
	}
	if err := machine.SetKey(pressedControl, false); err != nil {
		return systemBackendError(frontend.FailureUnknown, err)
	}
	delete(backend.inputHolds, pressedControl)
	return nil
}

// Key scanning continues in virtual time on handsets that gate their CPU in
// the idle loop. Other boards use their retired instruction counter for input.
func inputTicks(machine systemMachine) uint64 {
	if clock, ok := machine.(interface{ inputTicks() uint64 }); ok {
		return clock.inputTicks()
	}
	return machine.Position().Instructions
}

func (backend *Backend) flushInputReleases(machine systemMachine) error {
	position := inputTicks(machine)
	if backend.pointer.releasePending && position >= backend.pointer.releaseAfter {
		if err := machine.SetTouch(backend.pointer.x, backend.pointer.y, false); err != nil {
			return systemBackendError(frontend.FailureUnknown, err)
		}
		backend.pointer = pointerHold{}
	}
	for control, hold := range backend.inputHolds {
		if hold.sources != 0 || !hold.releasePending || position < hold.releaseAfter {
			continue
		}
		if err := machine.SetKey(control, false); err != nil {
			return systemBackendError(frontend.FailureUnknown, err)
		}
		delete(backend.inputHolds, control)
	}
	return nil
}

func (backend *Backend) resetInputState() {
	clear(backend.inputSources)
	clear(backend.inputHolds)
	backend.pointer = pointerHold{}
}

func (backend *Backend) OfflineSIM() (bool, bool) {
	if reader, ok := backend.currentMachine().(frontend.OfflineSIMBackend); ok {
		return reader.OfflineSIM()
	}
	return false, false
}

func (backend *Backend) RestartWithOfflineSIM(ctx context.Context, inserted bool) error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	reader, ok := backend.currentMachine().(frontend.OfflineSIMBackend)
	if !ok {
		return errors.New("active machine has no offline SIM reader")
	}
	if err := reader.RestartWithOfflineSIM(ctx, inserted); err != nil {
		return err
	}
	backend.resetInputState()
	backend.resetFrameIdentity()
	backend.setState(frontend.StateRunning)
	return nil
}

// SupportsPointer reports whether the loaded board has a touch panel.
func (backend *Backend) SupportsPointer() bool {
	backend.mu.RLock()
	defer backend.mu.RUnlock()
	return backend.machine != nil && backend.touch
}

// QueuePointer applies one touch contact in panel coordinates. A press also
// moves an existing contact; a release shorter than the minimum guest input
// duration is completed by a later frame.
func (backend *Backend) QueuePointer(event frontend.PointerInputEvent) error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()

	machine := backend.currentMachine()
	if machine == nil {
		return systemBackendError(frontend.FailureBackendUnavailable, errors.New("no system machine is loaded"))
	}
	if !backend.SupportsPointer() {
		return errors.New("firmware board profile has no touch panel")
	}
	if event.Pressed {
		if err := machine.SetTouch(event.X, event.Y, true); err != nil {
			return systemBackendError(frontend.FailureUnknown, err)
		}
		if !backend.pointer.pressed {
			backend.pointer.releaseAfter = addSaturating(
				inputTicks(machine),
				backend.options.MinimumInputInstructions,
			)
		}
		backend.pointer.x, backend.pointer.y = event.X, event.Y
		backend.pointer.pressed = true
		backend.pointer.releasePending = false
		return nil
	}
	if !backend.pointer.pressed {
		return nil
	}
	backend.pointer.pressed = false
	if inputTicks(machine) < backend.pointer.releaseAfter {
		backend.pointer.releasePending = true
		return nil
	}
	if err := machine.SetTouch(backend.pointer.x, backend.pointer.y, false); err != nil {
		return systemBackendError(frontend.FailureUnknown, err)
	}
	backend.pointer = pointerHold{}
	return nil
}

var _ frontend.PointerBackend = (*Backend)(nil)

func addSaturating(left, right uint64) uint64 {
	if ^uint64(0)-left < right {
		return ^uint64(0)
	}
	return left + right
}

// resolveSystemControl maps a frontend control to the board control that
// should receive it, and reports whether the board has one.
func resolveSystemControl(frontendControl string, boardControls map[string]bool) (string, bool) {
	control := systemControl(frontendControl)
	if boardControls[control] {
		return control, true
	}
	switch {
	// Compal's central navigation key is labelled MENU.
	case control == "ok" && boardControls["menu"]:
		return "menu", true
	// Feature-phone menus are normally reached through the left soft button,
	// while the shared frontend also exposes an abstract MENU control for
	// application runtimes. Use the physical soft button only when a board has
	// no distinct menu key of its own.
	case control == "menu" && boardControls["soft-left"]:
		return "soft-left", true
	// A full-touch handset has no END key; its HOLD side key is what wakes and
	// locks the panel. The frontend has no HOLD control, so END drives it on a
	// board that offers HOLD and no END of its own.
	case control == "end" && boardControls["hold"]:
		return "hold", true
	// A touch handset has no menu key or soft button that MENU could mean,
	// so MENU drives HOLD as well. On a handset with a real END key this is
	// the only control left for HOLD, which wakes and unlocks the panel.
	case control == "menu" && boardControls["hold"]:
		return "hold", true
	}
	return control, false
}

func systemControl(control string) string {
	if strings.HasPrefix(control, "num") && len(control) == len("num0") && control[3] >= '0' && control[3] <= '9' {
		return "digit-" + control[3:]
	}
	if control == "hash" {
		return "pound"
	}
	return control
}

func (backend *Backend) ToolSnapshot(
	_ context.Context,
	kind frontend.ToolKind,
) (frontend.ToolSnapshot, error) {
	if kind != frontend.ToolCompatibility && kind != frontend.ToolDebugger && kind != frontend.ToolLogs {
		return frontend.ToolSnapshot{}, fmt.Errorf("whole-phone %s tools are not implemented yet", kind)
	}
	backend.mu.RLock()
	machine := backend.machine
	input := backend.input
	warning := backend.mediaWarning
	backend.mu.RUnlock()
	if machine == nil {
		return frontend.ToolSnapshot{}, errors.New("no system machine is loaded")
	}
	identity := machine.Identity()
	position := machine.Position()
	lines := []string{
		"Input: " + input.DisplayName,
		"Firmware set SHA-256: " + input.SHA256,
		"Model: " + identity.Manufacturer + " " + identity.Model,
		"Build: " + identity.FirmwareBuild,
		"Profile: " + identity.FirmwareBuildID,
		"Board: " + identity.BoardID,
		"Platform: " + identity.PlatformID,
		fmt.Sprintf("CPU: %s | PC 0x%08x | instructions %d", identity.CPU.Name, position.PC, position.Instructions),
	}
	if warning != "" {
		lines = append(lines, "Persistent media warning: "+warning)
	}
	return frontend.ToolSnapshot{Title: "Whole-phone Compatibility", Lines: lines}, nil
}

func (backend *Backend) Close() error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()

	backend.mu.RLock()
	machine := backend.machine
	backend.mu.RUnlock()
	var errs []error
	if machine != nil {
		// Persist while contentID is still available. Clearing the backend first
		// silently skipped media saving on ordinary window close.
		if err := backend.persistCurrentMedia(machine); err != nil {
			return err
		}
	}

	backend.mu.Lock()
	files := backend.firmwareFiles
	backend.machine = nil
	backend.firmwareFiles = nil
	backend.input = frontend.InputInfo{}
	backend.state = frontend.StateEmpty
	backend.contentID = ""
	backend.mediaWarning = ""
	backend.mediaRestoreFailed = false
	backend.mediaRestorePending = false
	backend.controls = nil
	backend.frameHash = ""
	backend.frameSequence = 0
	backend.resetInputState()
	backend.mu.Unlock()

	if machine != nil {
		errs = append(errs, machine.Close())
	}
	for _, file := range files {
		errs = append(errs, file.Close())
	}
	return errors.Join(errs...)
}

func (backend *Backend) currentMachine() systemMachine {
	backend.mu.RLock()
	defer backend.mu.RUnlock()
	return backend.machine
}

func (backend *Backend) setState(state frontend.BackendState) {
	backend.mu.Lock()
	backend.state = state
	backend.mu.Unlock()
}

func (backend *Backend) resetFrameIdentity() {
	backend.mu.Lock()
	backend.frameHash = ""
	backend.frameSequence = 0
	backend.mu.Unlock()
}

func (backend *Backend) persistCurrentMedia(machine systemMachine) error {
	if backend.options.DisableMediaPersistence || machine == nil {
		return nil
	}
	backend.mu.RLock()
	contentID := backend.contentID
	restoreFailed := backend.mediaRestoreFailed
	restorePending := backend.mediaRestorePending
	backend.mu.RUnlock()
	// A fresh machine opened after a restore error must not replace the user's
	// unreadable media with its default contents. The warning remains visible.
	if contentID == "" || restoreFailed {
		return nil
	}
	path, err := backend.mediaPath(contentID)
	if err != nil {
		return err
	}
	if restorePending {
		// Storage may become accessible after Open. Check for an existing save
		// before writing the fresh session, so newly visible media stays intact.
		exists, err := existingMediaFile(path)
		if err != nil {
			return fmt.Errorf("inspect phone media after storage failure: %w", err)
		}
		if exists {
			backend.mu.Lock()
			backend.mediaRestoreFailed = true
			backend.mediaRestorePending = false
			backend.mediaWarning = "persistent phone media became available after opening; existing media is preserved and this session will not overwrite it"
			backend.mu.Unlock()
			return nil
		}
	}
	media, err := machine.SaveMedia()
	if err != nil {
		return fmt.Errorf("capture persistent phone media: %w", err)
	}
	if err := writeMediaFile(path, media); err != nil {
		return fmt.Errorf("save persistent phone media: %w", err)
	}
	if restorePending {
		backend.mu.Lock()
		backend.mediaRestorePending = false
		backend.mediaWarning = ""
		backend.mu.Unlock()
	}
	return nil
}

// restoreMedia reports whether a failed restore found existing media that must
// be preserved. Storage errors before a file is found remain retryable.
func (backend *Backend) restoreMedia(machine systemMachine, contentID string) (bool, error) {
	path, err := backend.mediaPath(contentID)
	if err != nil {
		return false, err
	}
	media, err := readMediaFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		exists, _ := existingMediaFile(path)
		return exists, fmt.Errorf("read persistent phone media: %w", err)
	}
	if err := machine.LoadMedia(media); err != nil {
		return true, fmt.Errorf("restore persistent phone media: %w", err)
	}
	return false, nil
}

func existingMediaFile(path string) (bool, error) {
	for _, candidate := range []string{path, path + ".bak"} {
		info, err := os.Lstat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("phone media path %q is not a regular file", candidate)
		}
		return true, nil
	}
	return false, nil
}

func (backend *Backend) mediaPath(contentID string) (string, error) {
	root := backend.options.MediaRoot
	if root == "" {
		configRoot, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(configRoot, "ARAM", "system-media")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(root, contentID+".arammedia"), nil
}

func writeMediaFile(path string, media systemmachine.MediaState) error {
	if media.FirmwareBuildID == "" || len(media.FirmwareBuildID) > int(maxMediaBuildIDBytes) {
		return errors.New("persistent media has an invalid firmware build ID")
	}
	if uint64(len(media.Flash)) > maxMediaSectionBytes || uint64(len(media.NAND)) > maxMediaSectionBytes ||
		uint64(len(media.SecondaryFlash)) > maxMediaSectionBytes ||
		uint64(len(media.OneNANDSpare)) > maxMediaSectionBytes {
		return errors.New("persistent media exceeds the host integration limit")
	}
	extended := len(media.SecondaryFlash) != 0 || len(media.OneNANDSpare) != 0
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".arammedia-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	fail := func(writeErr error) error {
		_ = temporary.Close()
		return writeErr
	}
	if _, err := temporary.Write(mediaMagic); err != nil {
		return fail(err)
	}
	hash := sha256.New()
	output := io.MultiWriter(temporary, hash)
	header := []any{
		mediaSchemaVersion,
		uint32(len(media.FirmwareBuildID)),
		uint64(len(media.Flash)),
		uint64(len(media.NAND)),
	}
	sections := [][]byte{[]byte(media.FirmwareBuildID), media.Flash, media.NAND}
	if extended {
		header[0] = mediaExtendedSchemaVersion
		header = append(header, uint64(len(media.SecondaryFlash)), uint64(len(media.OneNANDSpare)))
		sections = append(sections, media.SecondaryFlash, media.OneNANDSpare)
	}
	for _, value := range header {
		if err := binary.Write(output, binary.LittleEndian, value); err != nil {
			return fail(err)
		}
	}
	for _, bytes := range sections {
		if _, err := output.Write(bytes); err != nil {
			return fail(err)
		}
	}
	if _, err := temporary.Write(hash.Sum(nil)); err != nil {
		return fail(err)
	}
	if err := temporary.Sync(); err != nil {
		return fail(err)
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return replaceFile(path, temporaryPath)
}

func readMediaFile(path string) (systemmachine.MediaState, error) {
	file, err := savefile.Open(path)
	if err != nil {
		return systemmachine.MediaState{}, err
	}
	defer file.Close()
	magic := make([]byte, len(mediaMagic))
	if _, err := io.ReadFull(file, magic); err != nil {
		return systemmachine.MediaState{}, err
	}
	if string(magic) != string(mediaMagic) {
		return systemmachine.MediaState{}, errors.New("persistent media magic is invalid")
	}
	hash := sha256.New()
	input := io.TeeReader(file, hash)
	var version, buildLength uint32
	var flashLength, nandLength uint64
	for _, value := range []any{&version, &buildLength, &flashLength, &nandLength} {
		if err := binary.Read(input, binary.LittleEndian, value); err != nil {
			return systemmachine.MediaState{}, err
		}
	}
	if version != mediaSchemaVersion && version != mediaExtendedSchemaVersion {
		return systemmachine.MediaState{}, fmt.Errorf("persistent media schema %d is unsupported", version)
	}
	var secondaryLength, spareLength uint64
	if version == mediaExtendedSchemaVersion {
		for _, value := range []any{&secondaryLength, &spareLength} {
			if err := binary.Read(input, binary.LittleEndian, value); err != nil {
				return systemmachine.MediaState{}, err
			}
		}
		// Schema 2 exists only to carry at least one of the two sections.
		if secondaryLength == 0 && spareLength == 0 {
			return systemmachine.MediaState{}, errors.New("persistent media section lengths are invalid")
		}
	}
	if buildLength == 0 || buildLength > maxMediaBuildIDBytes ||
		flashLength == 0 || flashLength > maxMediaSectionBytes ||
		nandLength == 0 || nandLength > maxMediaSectionBytes ||
		secondaryLength > maxMediaSectionBytes || spareLength > maxMediaSectionBytes {
		return systemmachine.MediaState{}, errors.New("persistent media section lengths are invalid")
	}
	build := make([]byte, int(buildLength))
	flash := make([]byte, int(flashLength))
	nand := make([]byte, int(nandLength))
	var secondary, spare []byte
	if secondaryLength != 0 {
		secondary = make([]byte, int(secondaryLength))
	}
	if spareLength != 0 {
		spare = make([]byte, int(spareLength))
	}
	for _, bytes := range [][]byte{build, flash, nand, secondary, spare} {
		if _, err := io.ReadFull(input, bytes); err != nil {
			return systemmachine.MediaState{}, err
		}
	}
	wantDigest := make([]byte, sha256.Size)
	if _, err := io.ReadFull(file, wantDigest); err != nil {
		return systemmachine.MediaState{}, err
	}
	var trailing [1]byte
	if count, trailingErr := file.Read(trailing[:]); count != 0 || trailingErr == nil {
		return systemmachine.MediaState{}, errors.New("persistent media has trailing data")
	} else if !errors.Is(trailingErr, io.EOF) {
		return systemmachine.MediaState{}, trailingErr
	}
	if !equalBytes(hash.Sum(nil), wantDigest) {
		return systemmachine.MediaState{}, errors.New("persistent media checksum does not match")
	}
	return systemmachine.MediaState{
		FirmwareBuildID: string(build),
		Flash:           flash,
		NAND:            nand,
		SecondaryFlash:  secondary,
		OneNANDSpare:    spare,
	}, nil
}

func replaceFile(path, temporaryPath string) error {
	return savefile.Replace(temporaryPath, path)
}

func equalBytes(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	var difference byte
	for index := range left {
		difference |= left[index] ^ right[index]
	}
	return difference == 0
}

func systemBackendError(kind frontend.FailureKind, err error) error {
	return &frontend.BackendError{
		Kind:    kind,
		Backend: "aram-core system machine",
		Reason:  err.Error(),
		Err:     err,
	}
}

var (
	_ frontend.OpenProgressBackend = (*Backend)(nil)
	_ frontend.CapabilityBackend   = (*Backend)(nil)
	_ frontend.CommandBackend      = (*Backend)(nil)
	_ frontend.VideoBackend        = (*Backend)(nil)
	_ frontend.FrameBackend        = (*Backend)(nil)
	_ frontend.InputBackend        = (*Backend)(nil)
	_ frontend.ToolBackend         = (*Backend)(nil)
	_ frontend.BackendNamer        = (*Backend)(nil)
)
