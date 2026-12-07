package integration

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-core/cheat"
	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-core/cpu"
	"github.com/mirusu400/aram-core/loader"
	"github.com/mirusu400/aram-core/runtime"
	"github.com/mirusu400/aram-emu/internal/productconfig"
	"github.com/mirusu400/aram-emu/internal/savefile"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/client"
	"github.com/mirusu400/aram-networkd/protocol"
)

const (
	stateSchemaVersion = 1
	maxStateHeaderSize = 64 * 1024
)

var stateMagic = []byte("ARAMSTATE\x00")

type Backend struct {
	operationMu   sync.Mutex
	mu            sync.RWMutex
	factory       aramcore.Factory
	machine       aramcore.Machine
	sourceFile    *os.File
	source        aramcore.Source
	input         frontend.InputInfo
	stateRoot     string
	audio         frontend.AudioSettings
	fontChoice    string
	cpuChoice     string
	runRequested  bool
	lastFrameHash uint64
	// clockConfigured records that a frontend selected the handset clock. Until
	// then machines keep the core's fixed start date, so headless probes stay
	// reproducible.
	clockConfigured bool
	clockOffset     time.Duration
	// lastFramePixels retains the last published frame so the next one can be
	// compared against it exactly instead of hashed.
	lastFramePixels []byte
	// lastPresentation is the core presentation sequence the published frame
	// came from, for backends that report one.
	lastPresentation uint64
	frameSequence    uint64

	imageSHA256        string
	cheatStore         *cheatCatalogStore
	cheats             *cheat.Library
	cheatUnavailable   string
	cheatImported      bool
	cheatCatalogSource string
	cheatIdentity      string
	cheatApplyWarning  string
	// Protected by operationMu, together with guest execution and lifecycle.
	memorySession uint64
	memoryTool    memoryToolState
	network       client.TCPTransport
	smsRelay      virtualSMSRelay
	smsMu         sync.Mutex
	pendingSMS    pendingVirtualSMS
	smsPollActive bool
	nextSMSPoll   time.Time
	// Experimental guest framebuffer override (widescreen). Zero keeps the
	// device-native geometry. Applied when the next machine is created.
	displayWidth  int
	displayHeight int
	// displayAspect widens each title from its own native height to this shape
	// (experimental widescreen). The zero value keeps the native width.
	displayAspect image.Point
}

func NewBackend(factory aramcore.Factory) *Backend {
	return newApplicationBackend(factory, nil)
}

func newApplicationBackend(factory aramcore.Factory, embedded *client.NetworkSession) *Backend {
	var relay virtualSMSRelay
	if factory == nil {
		configured, session := productconfig.ApplicationFactoryWithSession(embedded)
		factory = configured
		if session != nil {
			relay = session
		}
	}
	backend := &Backend{factory: factory, smsRelay: relay, cheatStore: newCheatCatalogStore()}
	// Experimental widescreen: a dev-only env default for the guest framebuffer
	// geometry. The frontend's Experiments panel overrides this at runtime via
	// ConfigureDisplay; both flow through factoryForCreate.
	if w, h := experimentalFramebufferSize(); w > 0 && h > 0 {
		backend.displayWidth, backend.displayHeight = w, h
	}
	return backend
}

func (backend *Backend) BackendName() string {
	return "aram-core"
}

// experimentalFramebufferSize reads ARAM_FB_WIDTH/ARAM_FB_HEIGHT for the
// widescreen probe. Zero disables the override.
func experimentalFramebufferSize() (int, int) {
	parse := func(name string) int {
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			return 0
		}
		n := 0
		for _, r := range value {
			if r < '0' || r > '9' {
				return 0
			}
			n = n*10 + int(r-'0')
		}
		return n
	}
	return parse("ARAM_FB_WIDTH"), parse("ARAM_FB_HEIGHT")
}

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
	if request.Firmware {
		return frontend.InputInfo{
				DisplayName: displayName(request),
				Format:      "firmware",
			}, backendError(
				frontend.FailureUnsupportedProfile,
				errors.New("system-mode firmware loading is not implemented"),
			)
	}
	source, info, sourceFile, err := inspectSource(request)
	if err != nil {
		return info, backendError(frontend.FailureMalformedInput, err)
	}

	if progress != nil {
		progress(frontend.OpenStageLoading)
	}
	machine, err := backend.factoryForCreate().Create(ctx, source)
	if err != nil {
		_ = sourceFile.Close()
		return info, backendError(classifyFactoryError(err, source.Format), err)
	}
	if machine == nil {
		_ = sourceFile.Close()
		return info, backendError(
			frontend.FailureBackendUnavailable,
			errors.New("core factory returned no machine"),
		)
	}
	if machine.State() == aramcore.StateEmpty {
		if err := machine.Load(ctx, source); err != nil {
			_ = machine.Close()
			_ = sourceFile.Close()
			return info, backendError(classifyMachineError(machine, err), err)
		}
	}
	routes, err := networkRoutes(machine)
	if err != nil {
		_ = machine.Close()
		if sourceFile != nil {
			_ = sourceFile.Close()
		}
		return info, backendError(frontend.FailureUnknown, err)
	}
	var imageSHA256 string
	if provider, ok := machine.(interface {
		ImageInfo() application.ImageInfo
	}); ok {
		imageInfo := provider.ImageInfo()
		info.Format = string(imageInfo.SourceKind)
		info.ProfileID = imageInfo.ProfileID
		source.ProfileID = imageInfo.ProfileID
		imageSHA256 = imageInfo.ImageSHA256
		info.ImageSHA256 = imageSHA256
	} else if provider, ok := machine.(interface {
		CheatImageSHA256() string
		CheatProfileID() string
	}); ok {
		// SKVM executes Java classes rather than a mapped ARM image. Its class
		// digest is the equivalent stable executable identity and also keys the
		// deterministic virtual class regions used by the cheat engine.
		imageSHA256 = provider.CheatImageSHA256()
		info.ImageSHA256 = imageSHA256
		info.ProfileID = provider.CheatProfileID()
		source.ProfileID = info.ProfileID
	} else if _, ok := machine.(interface{ GNEX32PresentCount() uint64 }); ok {
		info.Format = string(loader.KindGNEX)
		info.ProfileID = application.GNEX32VirusProfileID
		source.Format = info.Format
		source.ProfileID = info.ProfileID
	}
	// Wrapping happens before the machine is published so every later command
	// goes through the wrapper that serializes cheats with guest execution.
	machine, library, cheatUnavailable := attachCheats(machine)
	// Restore before publishing the replacement machine. If the save is
	// unreadable, leave the currently loaded title intact and report the cause
	// instead of silently starting the new title with empty progress.
	if oldMachine := backend.currentMachine(); oldMachine != nil {
		if err := backend.persistSaveData(oldMachine, backend.currentInputHash()); err != nil {
			_ = machine.Close()
			if sourceFile != nil {
				_ = sourceFile.Close()
			}
			return info, backendError(frontend.FailureUnknown, fmt.Errorf("save current title before replacement: %w", err))
		}
	}
	if err := backend.restoreSaveData(machine, info.SHA256); err != nil {
		_ = machine.Close()
		if sourceFile != nil {
			_ = sourceFile.Close()
		}
		return info, backendError(frontend.FailureUnknown, err)
	}

	backend.network.SetRoutes(routes)
	backend.mu.Lock()
	oldMachine := backend.machine
	oldFile := backend.sourceFile
	backend.machine = machine
	backend.pendingSMS = pendingVirtualSMS{}
	backend.sourceFile = sourceFile
	backend.source = source
	backend.input = info
	backend.runRequested = false
	backend.lastFrameHash = 0
	backend.lastFramePixels = nil
	backend.lastPresentation = 0
	backend.frameSequence = 0
	backend.cheats = library
	backend.invalidateMemoryTool()
	backend.cheatUnavailable = cheatUnavailable
	backend.cheatImported = false
	backend.cheatCatalogSource = ""
	backend.cheatIdentity = ""
	backend.cheatApplyWarning = ""
	backend.imageSHA256 = imageSHA256
	backend.mu.Unlock()

	if oldMachine != nil {
		_ = oldMachine.Close()
	}
	if oldFile != nil {
		_ = oldFile.Close()
	}

	// Catalog defaults must be in guest memory before Open returns, because
	// the shell starts the machine immediately afterwards and a repair such
	// as skipping a dead authentication server patches code the guest runs
	// while booting. Waiting for the Cheat Manager to import the catalog
	// left default-enabled cheats inert until the first reset. A title with
	// no published document or an unreachable database is an ordinary open;
	// the panel retries and reports when asked.
	if library != nil {
		ensureCtx, cancel := context.WithTimeout(ctx, openCheatEnsureTimeout)
		_, _ = backend.ensureCheatCatalog(ensureCtx, library, false)
		cancel()
	}
	return info, nil
}

func inspectSource(
	request frontend.OpenRequest,
) (aramcore.Source, frontend.InputInfo, *os.File, error) {
	// A host without a readable filesystem path (the web/wasm build) hands the
	// input in-band as bytes. Inspect and load from memory, with no os access.
	if len(request.Data) > 0 {
		return inspectSourceBytes(request)
	}
	if request.Path == "" {
		return aramcore.Source{}, frontend.InputInfo{
			DisplayName: request.DisplayName,
		}, nil, errors.New("the selected document has no backend-readable path or handle")
	}

	sourceFile, err := os.Open(request.Path)
	if err != nil {
		return aramcore.Source{}, frontend.InputInfo{
			DisplayName: displayName(request),
		}, nil, err
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = sourceFile.Close()
		}
	}()
	fileInfo, err := sourceFile.Stat()
	if err != nil {
		return aramcore.Source{}, frontend.InputInfo{
			DisplayName: displayName(request),
		}, nil, err
	}
	if fileInfo.IsDir() {
		return aramcore.Source{}, frontend.InputInfo{
			DisplayName: displayName(request),
			Format:      "firmware-directory",
		}, nil, errors.New("firmware directory machines are not implemented by aram-core")
	}
	if !fileInfo.Mode().IsRegular() {
		return aramcore.Source{}, frontend.InputInfo{
			DisplayName: displayName(request),
		}, nil, errors.New("the selected input is not a regular file")
	}

	absolute, err := filepath.Abs(request.Path)
	if err != nil {
		absolute = request.Path
	}
	report, err := loader.Inspect(absolute, sourceFile, fileInfo.Size())
	if err != nil {
		return aramcore.Source{}, frontend.InputInfo{
			DisplayName: displayName(request),
		}, nil, err
	}
	if request.ExpectedSHA256 != "" &&
		!strings.EqualFold(report.SHA256, request.ExpectedSHA256) {
		return aramcore.Source{}, frontend.InputInfo{
				DisplayName: displayName(request),
				Format:      string(report.Kind),
				Size:        report.Size,
				SHA256:      report.SHA256,
			}, nil, fmt.Errorf(
				"input SHA-256 mismatch (expected %s, got %s)",
				request.ExpectedSHA256,
				report.SHA256,
			)
	}
	name := request.DisplayName
	if name == "" {
		name = filepath.Base(report.Path)
	}
	source := aramcore.Source{
		Name:     name,
		Path:     report.Path,
		Format:   string(report.Kind),
		SHA256:   report.SHA256,
		ReaderAt: sourceFile,
		Size:     report.Size,
	}
	info := frontend.InputInfo{
		DisplayName: name,
		Format:      string(report.Kind),
		Size:        report.Size,
		SHA256:      report.SHA256,
	}
	closeOnError = false
	return source, info, sourceFile, nil
}

// inspectSourceBytes is the in-memory counterpart of inspectSource for hosts
// that deliver the input as bytes rather than a filesystem path (web/wasm). It
// inspects and hashes the bytes through the same loader used for files, then
// backs the aramcore.Source with a bytes.Reader. It returns a nil *os.File
// because there is no descriptor to own; callers guard the returned file before
// closing it.
func inspectSourceBytes(
	request frontend.OpenRequest,
) (aramcore.Source, frontend.InputInfo, *os.File, error) {
	name := request.DisplayName
	if name == "" {
		name = "input"
	}
	report, err := loader.InspectBytes(name, request.Data)
	if err != nil {
		return aramcore.Source{}, frontend.InputInfo{
			DisplayName: name,
		}, nil, err
	}
	if request.ExpectedSHA256 != "" &&
		!strings.EqualFold(report.SHA256, request.ExpectedSHA256) {
		return aramcore.Source{}, frontend.InputInfo{
				DisplayName: name,
				Format:      string(report.Kind),
				Size:        report.Size,
				SHA256:      report.SHA256,
			}, nil, fmt.Errorf(
				"input SHA-256 mismatch (expected %s, got %s)",
				request.ExpectedSHA256,
				report.SHA256,
			)
	}
	source := aramcore.Source{
		Name:     name,
		Format:   string(report.Kind),
		SHA256:   report.SHA256,
		ReaderAt: bytes.NewReader(request.Data),
		Size:     report.Size,
	}
	info := frontend.InputInfo{
		DisplayName: name,
		Format:      string(report.Kind),
		Size:        report.Size,
		SHA256:      report.SHA256,
	}
	return source, info, nil, nil
}

func (backend *Backend) State() frontend.BackendState {
	backend.mu.RLock()
	machine := backend.machine
	runRequested := backend.runRequested
	backend.mu.RUnlock()
	if machine == nil {
		return frontend.StateEmpty
	}
	state := machine.State()
	if runRequested {
		switch state {
		case aramcore.StateReady, aramcore.StateRunning, aramcore.StatePaused:
			return frontend.StateRunning
		}
	}
	switch state {
	case aramcore.StateReady:
		return frontend.StateReady
	case aramcore.StateRunning:
		return frontend.StateRunning
	case aramcore.StatePaused:
		return frontend.StatePaused
	case aramcore.StateStopped:
		return frontend.StateStopped
	case aramcore.StateFaulted:
		return frontend.StateFaulted
	default:
		return frontend.StateEmpty
	}
}

func (backend *Backend) Supports(command frontend.BackendCommand) bool {
	return backend.Capability(command).Supported
}

func (backend *Backend) Capability(command frontend.BackendCommand) frontend.Capability {
	machine := backend.currentMachine()
	if machine == nil {
		return frontend.Capability{Reason: "No aram-core machine is loaded"}
	}
	state := backend.State()
	backend.mu.RLock()
	gvmDiagnostic := backend.input.ProfileID == application.GVMKernelProfileID
	backend.mu.RUnlock()
	if gvmDiagnostic {
		if command == frontend.CommandStart && state != frontend.StateReady {
			return frontend.Capability{Reason: "Reset the GVM diagnostic before starting another dispatch"}
		}
		switch command {
		case frontend.CommandPauseResume, frontend.CommandFrame:
			return frontend.Capability{Reason: "The GVM diagnostic profile cannot continue past a service boundary"}
		case frontend.CommandLoadState, frontend.CommandSaveState:
			return frontend.Capability{Reason: "The GVM diagnostic profile does not support save states"}
		}
	}
	supported := false
	switch command {
	case frontend.CommandStart:
		// Stopped is startable too: a title that exited on its own (a Clet's
		// MC_knlExit) restarts by re-bootstrapping on Start, so the user can
		// relaunch it without a separate Reset.
		supported = state == frontend.StateReady ||
			state == frontend.StatePaused ||
			state == frontend.StateStopped
	case frontend.CommandPauseResume:
		supported = state == frontend.StateRunning || state == frontend.StatePaused
	case frontend.CommandStop:
		supported = state == frontend.StateRunning || state == frontend.StatePaused
	case frontend.CommandReset:
		supported = state != frontend.StateEmpty && state != frontend.StateFaulted
	case frontend.CommandFrame:
		supported = state == frontend.StateReady ||
			state == frontend.StatePaused
	case frontend.CommandLoadState, frontend.CommandSaveState:
		// Save and load stay available while running: ExecuteCommand and
		// RunFrame share operationMu, so a slot is snapshotted or restored
		// atomically between guest frames. Requiring a pause first was a
		// needless step for the common mid-play quick save / quick load.
		supported = state != frontend.StateEmpty
	case frontend.CommandFastForward:
		return frontend.Capability{
			Reason: "The core machine contract does not expose speed control yet",
		}
	case frontend.CommandRewind:
		return frontend.Capability{
			Reason: "The core machine contract does not expose rewind history yet",
		}
	default:
		return frontend.Capability{Reason: "Unknown backend command"}
	}
	if !supported {
		return frontend.Capability{
			Reason: fmt.Sprintf("%s is unavailable while the machine is %s", command, state),
		}
	}
	return frontend.Capability{Supported: true}
}

func (backend *Backend) Execute(
	ctx context.Context,
	command frontend.BackendCommand,
) error {
	return backend.ExecuteCommand(ctx, frontend.CommandRequest{
		Command: command,
		Slot:    0,
		Speed:   1,
	})
}

func (backend *Backend) ExecuteCommand(
	ctx context.Context,
	request frontend.CommandRequest,
) error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()

	capability := backend.Capability(request.Command)
	if !capability.Supported {
		return errors.New(capability.Reason)
	}
	machine := backend.currentMachine()
	if machine == nil {
		return backendError(
			frontend.FailureBackendUnavailable,
			errors.New("no aram-core machine is loaded"),
		)
	}

	var err error
	switch request.Command {
	case frontend.CommandStart:
		if machine.State() == aramcore.StateStopped {
			backend.network.Close()
			backend.invalidateMemoryTool()
			// The guest ended (for example a first-run Clet's MC_knlExit).
			// Re-bootstrap it — preserving the title's writable storage — so
			// Start restarts an exited title instead of doing nothing. The
			// reload reads the save the exited run wrote (에픽크로니클PE's
			// gopt.sav), which is exactly what its "restart required" notice
			// asks for.
			if resetErr := machine.Reset(ctx); resetErr != nil {
				err = resetErr
				break
			}
		}
		err = machine.Start(ctx)
		if err == nil {
			err = backend.stepNetwork(machine)
		}
		if err == nil {
			backend.setRunRequested(machineCanContinue(machine.State()))
			if !machineCanContinue(machine.State()) {
				backend.invalidateMemoryTool()
			}
		}
	case frontend.CommandPauseResume:
		if backend.runningRequested() {
			backend.setRunRequested(false)
		} else {
			backend.setRunRequested(machineCanContinue(machine.State()))
		}
	case frontend.CommandStop:
		backend.invalidateMemoryTool()
		backend.setRunRequested(false)
		err = machine.Stop()
		if err == nil || machine.State() == aramcore.StateFaulted {
			backend.network.Close()
		}
		if err == nil {
			err = backend.persistSaveData(machine, backend.currentInputHash())
		}
	case frontend.CommandReset:
		backend.setRunRequested(false)
		backend.invalidateMemoryTool()
		// Capture the current writable storage before the reset re-bootstraps
		// the guest, so a save written this run is not lost on restart.
		persistErr := backend.persistSaveData(machine, backend.currentInputHash())
		resetErr := machine.Reset(ctx)
		if resetErr == nil || machine.State() == aramcore.StateFaulted {
			backend.network.Close()
		}
		err = errors.Join(persistErr, resetErr)
	case frontend.CommandFrame:
		err = backend.stepFrame(ctx, machine)
		if err == nil && !machineCanContinue(machine.State()) {
			backend.invalidateMemoryTool()
		}
	case frontend.CommandSaveState:
		err = backend.saveState(request.Slot)
	case frontend.CommandLoadState:
		backend.invalidateMemoryTool()
		// Preserve the play intent across a load so a mid-game quick-load
		// resumes from the restored slot instead of forcing a pause. Core
		// LoadState rejects a bad slot before mutating, so on failure the
		// machine is unchanged and it is safe to keep running.
		resume := backend.runningRequested()
		if err = backend.loadState(request.Slot); err == nil {
			backend.network.Close()
			backend.setRunRequested(resume && machineCanContinue(machine.State()))
		}
	default:
		err = fmt.Errorf("unsupported backend command %q", request.Command)
	}
	if err != nil {
		return backendError(classifyMachineError(machine, err), err)
	}
	return nil
}

// RunFrame advances one guest presentation quantum while preserving the
// product-level running intent across the core's deterministic frame yield.
func (backend *Backend) RunFrame(ctx context.Context) error {
	return backend.runFrame(ctx, false)
}

func (backend *Backend) runFrame(ctx context.Context, receiveSMS bool) error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()

	if !backend.runningRequested() {
		return nil
	}
	machine := backend.currentMachine()
	if machine == nil {
		backend.setRunRequested(false)
		return backendError(
			frontend.FailureBackendUnavailable,
			errors.New("no aram-core machine is loaded"),
		)
	}
	// A handset key can synchronously exit the guest to its WAP browser.
	// Finish the normal stop path even when it happened between frame ticks.
	if machine.State() != aramcore.StateStopped {
		if err := backend.stepFrame(ctx, machine); err != nil {
			backend.setRunRequested(false)
			return backendError(classifyMachineError(machine, err), err)
		}
	}
	if !machineCanContinue(machine.State()) {
		return backend.finishGuestRun(machine)
	} else if receiveSMS {
		backend.pollVirtualSMS()
	}
	return nil
}

// Called under operationMu on the transition out of a running guest.
func (backend *Backend) finishGuestRun(machine aramcore.Machine) error {
	backend.invalidateMemoryTool()
	backend.setRunRequested(false)
	backend.network.Close()
	if err := backend.persistSaveData(machine, backend.currentInputHash()); err != nil {
		return backendError(frontend.FailureUnknown, err)
	}
	return nil
}

func (backend *Backend) stepFrame(ctx context.Context, machine aramcore.Machine) error {
	if err := machine.StepFrame(ctx); err != nil {
		if machine.State() == aramcore.StateFaulted {
			backend.network.Close()
		}
		return err
	}
	return backend.stepNetwork(machine)
}

func (backend *Backend) VideoFrame() frontend.VideoFrame {
	machine := backend.currentMachine()
	if machine == nil {
		return frontend.VideoFrame{}
	}
	unwrapped := unwrapMachine(machine)
	if presenter, ok := unwrapped.(coreVideoPresenter); ok {
		return backend.presentedTimedVideoFrame(presenter)
	}
	if presenter, ok := unwrapped.(coreFramePresenter); ok {
		return backend.presentedVideoFrame(presenter)
	}
	frame := machine.Framebuffer()
	if frame == nil || frame.Bounds().Dx() <= 0 || frame.Bounds().Dy() <= 0 {
		return frontend.VideoFrame{}
	}
	backend.mu.Lock()
	// frameChanged always runs, even for the first frame, so the comparison
	// baseline is recorded before the next tick reads it.
	changed := backend.frameChanged(frame)
	if backend.frameSequence == 0 || changed {
		backend.frameSequence++
	}
	sequence := backend.frameSequence
	backend.mu.Unlock()
	return frontend.VideoFrame{Image: frame, Sequence: sequence}
}

func (backend *Backend) QueueInput(event frontend.InputEvent) error {
	machine := backend.currentMachine()
	if machine == nil {
		return backendError(
			frontend.FailureBackendUnavailable,
			errors.New("no aram-core machine is loaded"),
		)
	}
	// A key-down may have opened a handset page and exited the guest. The
	// host still releases that key, even though there is no guest to notify.
	if !event.Pressed && machine.State() == aramcore.StateStopped {
		return nil
	}
	err := machine.QueueInput(aramcore.InputEvent{
		Control: event.Control,
		Pressed: event.Pressed,
		At:      event.At,
	})
	if err != nil || machine.State() != aramcore.StateStopped {
		return err
	}
	// A stopped guest gets no more frame ticks from the UI. Flush its save
	// here if a simultaneous final frame or title change hasn't done so.
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	current := backend.currentMachine()
	if current != nil && current.State() == aramcore.StateStopped && backend.runningRequested() {
		return backend.finishGuestRun(current)
	}
	return nil
}

// ExternalRequests returns a detached snapshot of guest-requested handset
// actions. operationMu keeps the snapshot tied to the same loaded machine as a
// concurrent frame, close, or replacement.
func (backend *Backend) ExternalRequests() []frontend.ExternalRequest {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	machine := backend.currentMachine()
	requests, ok := machine.(aramcore.ExternalRequestMachine)
	if !ok {
		return nil
	}
	coreRequests := requests.ExternalRequests()
	result := make([]frontend.ExternalRequest, len(coreRequests))
	for index, request := range coreRequests {
		result[index] = frontend.ExternalRequest{
			Sequence: request.Sequence,
			GuestNS:  request.GuestNS,
			Kind:     frontend.ExternalRequestKind(request.Kind),
			Target:   request.Target,
			Data:     append([]byte(nil), request.Data...),
		}
		if request.Kind == aramcore.ExternalRequestBrowser && protocol.IsRankingPageURL(request.Target) {
			result[index].Kind = frontend.ExternalRequestRanking
		}
	}
	return result
}

// ClearExternalRequests acknowledges every request through the supplied
// backend-owned sequence token.
func (backend *Backend) ClearExternalRequests(through uint64) {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	machine := backend.currentMachine()
	if requests, ok := machine.(aramcore.ExternalRequestMachine); ok {
		requests.ClearExternalRequests(through)
	}
}

var _ frontend.ExternalRequestBackend = (*Backend)(nil)

func (backend *Backend) SupportsPointer() bool {
	pointer, ok := backend.currentMachine().(aramcore.PointerInputMachine)
	return ok && pointer.SupportsPointer()
}

func (backend *Backend) QueuePointer(event frontend.PointerInputEvent) error {
	pointer, ok := backend.currentMachine().(aramcore.PointerInputMachine)
	if !ok || !pointer.SupportsPointer() {
		return errors.New("loaded title does not support pointer input")
	}
	return pointer.QueuePointer(aramcore.PointerInputEvent{
		X: event.X, Y: event.Y, Pressed: event.Pressed, At: event.At,
	})
}

func (backend *Backend) ConfigureAudio(settings frontend.AudioSettings) error {
	if settings.OutputChannels != 0 && settings.OutputChannels != 1 && settings.OutputChannels != 2 {
		return fmt.Errorf("invalid audio output channel count %d", settings.OutputChannels)
	}
	backend.mu.Lock()
	backend.audio = settings
	backend.mu.Unlock()
	// The mix-mode policy applies live so an A/B comparison does not require
	// reopening the title; a machine that predates this method simply misses the
	// live update and picks the policy up when next created.
	if machine := backend.currentMachine(); machine != nil {
		if setter, ok := machine.(interface{ SetAudioMixMode(bool) }); ok {
			setter.SetAudioMixMode(settings.MixMode)
		}
	}
	return nil
}

// ConfigureStateRoot isolates save data and save-state slots for tooling that
// must not read or modify the operator's ordinary game saves. It must be set
// before opening a machine.
func (backend *Backend) ConfigureStateRoot(root string) error {
	root = strings.TrimSpace(root)
	if root == "" {
		return errors.New("state root is empty")
	}
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()
	backend.mu.RLock()
	open := backend.machine != nil
	backend.mu.RUnlock()
	if open {
		return errors.New("state root cannot change while a machine is open")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolve state root: %w", err)
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return fmt.Errorf("create state root: %w", err)
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	backend.stateRoot = absolute
	return nil
}

// Backend serves the optional font-selection interface so the shell can switch
// the handset fallback font.
var _ frontend.FontBackend = (*Backend)(nil)

// Backend serves the optional save backup interface so a user can export and
// restore a title's writable storage.
var _ frontend.SaveTransferBackend = (*Backend)(nil)

// ConfigureFont records the handset fallback font selection. A built-in name is
// stored directly; a user-supplied font file is built and registered once, and
// its content-addressed name is stored instead. The choice is baked into the
// core machine at creation, so it takes effect the next time a title is opened.
func (backend *Backend) ConfigureFont(settings frontend.FontSettings) error {
	name := settings.Name
	if len(settings.Data) > 0 {
		registered, err := runtime.RegisterHandsetFont(settings.Data)
		if err != nil {
			return err
		}
		name = registered
	}
	backend.mu.Lock()
	backend.fontChoice = name
	backend.mu.Unlock()
	return nil
}

// Backend serves the optional clock interface so a title reads the device's
// date and time, or the one the user set, instead of the core's fixed date.
var _ frontend.ClockBackend = (*Backend)(nil)

// hostNow is the device clock; tests replace it.
var hostNow = time.Now

// ConfigureClock records how far the handset clock is set from the device
// clock. The time is sampled when a machine is created, so it takes effect the
// next time a title is opened.
func (backend *Backend) ConfigureClock(settings frontend.ClockSettings) error {
	if guestWallEpochMillis(hostNow(), settings.Offset) <= 0 {
		return fmt.Errorf("handset clock offset %s is out of range", settings.Offset)
	}
	backend.mu.Lock()
	backend.clockConfigured = true
	backend.clockOffset = settings.Offset
	backend.mu.Unlock()
	return nil
}

// guestWallEpochMillis is the UTC start time that makes the guest's calendar
// show what the device shows at now, moved by offset. The guest handset keeps a
// fixed time zone, so the device's own zone is folded into the epoch: a title
// displays the user's local date and time wherever the device is.
func guestWallEpochMillis(now time.Time, offset time.Duration) int64 {
	target := now.Add(offset)
	_, zoneSeconds := target.Zone()
	guestZoneMillis := int64(runtime.DefaultDeviceConfig().TimezoneMins) * 60_000
	return target.UnixMilli() + int64(zoneSeconds)*1000 - guestZoneMillis
}

// ConfigureCPU records the CPU backend selection. An empty name keeps the
// default (the ARAM_CPU environment selection, or the precise interpreter); a
// known registered name is stored and baked into the next machine created, so
// it takes effect the next time a title is opened. An unknown name is rejected.
func (backend *Backend) ConfigureCPU(settings frontend.CPUSettings) error {
	name := settings.Name
	if name != "" {
		if _, err := application.ResolveCPUBackend(name); err != nil {
			return err
		}
	}
	backend.mu.Lock()
	backend.cpuChoice = name
	backend.mu.Unlock()
	return nil
}

// AvailableCPUBackends lists the selectable CPU backend names for the settings
// dropdown. Only the precise interpreter is present until a fast/native core
// registers itself.
func (backend *Backend) AvailableCPUBackends() []string {
	return application.CPUBackendNames()
}

// factoryForCreate returns the factory used to build the next machine with the
// current fallback-font selection applied. The default application.Factory is a
// value type, so setting the field on the returned copy never mutates the
// shared factory; injected factories that are not application.Factory are used
// unchanged.
func (backend *Backend) factoryForCreate() aramcore.Factory {
	backend.mu.RLock()
	factory := backend.factory
	fontChoice := backend.fontChoice
	cpuChoice := backend.cpuChoice
	clockConfigured := backend.clockConfigured
	clockOffset := backend.clockOffset
	audioMixMode := backend.audio.MixMode
	outputSampleRate := backend.audio.OutputSampleRate
	outputChannels := backend.audio.OutputChannels
	displayWidth := backend.displayWidth
	displayAspect := backend.displayAspect
	backend.mu.RUnlock()
	if concrete, ok := factory.(application.Factory); ok {
		concrete.FallbackFont = fontChoice
		if clockConfigured {
			concrete.WallEpochMillis = guestWallEpochMillis(hostNow(), clockOffset)
		}
		concrete.AudioMixMode = audioMixMode
		concrete.OutputSampleRate = outputSampleRate
		concrete.OutputChannels = outputChannels
		// A frontend CPU selection overrides the factory default (which already
		// reflects the ARAM_CPU environment); an unknown name is ignored so the
		// default core still runs.
		if cpuChoice != "" {
			if newCPU, err := application.ResolveCPUBackend(cpuChoice); err == nil {
				concrete.NewCPU = newCPU
			}
		}
		// Experimental widescreen: widen the guest framebuffer so the runtime's
		// screen-size query APIs report the larger canvas, keeping each loader's
		// native height. A camera-scrolled title fills the extra area; others
		// letterbox or leave margins. Width-only so it survives loaders (KTF) that
		// resize the frame from a package descriptor.
		if displayWidth > 0 {
			concrete.GuestWidthOverride = displayWidth
		}
		// The aspect request measures the width from each title's own native
		// height, so short and tall handsets come out at the same shape.
		if displayAspect.X > 0 && displayAspect.Y > 0 {
			concrete.GuestAspect = displayAspect
		}
		return concrete
	}
	return factory
}

// ConfigureDisplay overrides the guest framebuffer geometry for titles opened
// afterward. A zero width and height restore the device-native size; a zero
// aspect keeps the native width. Only a title that lays its scene out from the
// runtime-reported screen size (as camera-scrolled titles do) fills the extra
// area; others letterbox or leave margins. The size takes effect the next time
// a title is opened.
func (backend *Backend) ConfigureDisplay(settings frontend.DisplaySettings) error {
	w, h := settings.Width, settings.Height
	if w < 0 || h < 0 || w > 4096 || h > 4096 {
		return fmt.Errorf("invalid display geometry %dx%d", w, h)
	}
	if (w == 0) != (h == 0) {
		return fmt.Errorf("display geometry needs both width and height, or neither")
	}
	ax, ay := settings.AspectX, settings.AspectY
	if ax < 0 || ay < 0 || ax > 4096 || ay > 4096 || (ax == 0) != (ay == 0) {
		return fmt.Errorf("invalid display aspect %d:%d", ax, ay)
	}
	backend.mu.Lock()
	backend.displayWidth, backend.displayHeight = w, h
	backend.displayAspect = image.Pt(ax, ay)
	backend.mu.Unlock()
	return nil
}

func (backend *Backend) DrainAudio() frontend.AudioChunk {
	machine := backend.currentMachine()
	if machine == nil {
		return frontend.AudioChunk{}
	}
	// Application machines publish immutable PCM under a dedicated lock at a
	// service-advance commit point. This capability is safe to drain while a
	// slow StepFrame still owns operationMu; older machines retain the serialized
	// fallback below.
	if publisher, ok := unwrapMachine(machine).(interface {
		DrainPublishedAudio() aramcore.AudioChunk
	}); ok {
		return frontendAudioChunk(publisher.DrainPublishedAudio())
	}
	if !backend.operationMu.TryLock() {
		return frontend.AudioChunk{}
	}
	defer backend.operationMu.Unlock()

	machine = backend.currentMachine()
	if machine == nil {
		return frontend.AudioChunk{}
	}
	return frontendAudioChunk(machine.DrainAudio())
}

func frontendAudioChunk(chunk aramcore.AudioChunk) frontend.AudioChunk {
	return frontend.AudioChunk{
		SampleRate:   chunk.SampleRate,
		Channels:     chunk.Channels,
		PCM16:        chunk.PCM16,
		StartGuestNS: chunk.StartGuestNS,
		StartSample:  chunk.StartSample,
		Generation:   chunk.Generation,
	}
}

func (backend *Backend) ToolSnapshot(
	ctx context.Context,
	kind frontend.ToolKind,
) (frontend.ToolSnapshot, error) {
	switch kind {
	case frontend.ToolCompatibility:
		backend.mu.RLock()
		input := backend.input
		source := backend.source
		image := backend.imageSHA256
		backend.mu.RUnlock()
		return frontend.ToolSnapshot{
			Title: "Compatibility Report",
			Lines: []string{
				"Input: " + input.DisplayName,
				"Format: " + input.Format,
				"File SHA-256: " + input.SHA256,
				// The image identity is what cheat catalogs are keyed on, so
				// it belongs where a reporter can copy it.
				"Image SHA-256: " + emptyFallback(image, "unavailable"),
				"Profile: " + emptyFallback(input.ProfileID, "unselected"),
				"Core source: " + source.Path,
			},
		}, nil
	case frontend.ToolCheats:
		return backend.cheatSnapshot(ctx, false, "")
	case frontend.ToolMemory:
		return backend.memorySnapshot(ctx)
	case frontend.ToolDebugger:
		machine := backend.currentMachine()
		if machine == nil {
			return frontend.ToolSnapshot{}, backendError(
				frontend.FailureBackendUnavailable,
				errors.New("no aram-core machine is loaded"),
			)
		}
		lines := []string{
			"CPU backend: portable interpreter",
			"State: " + machine.State().String(),
		}
		core := unwrapMachine(machine)
		if provider, ok := core.(interface {
			ImageInfo() application.ImageInfo
		}); ok {
			info := provider.ImageInfo()
			lines = append(lines,
				"Image: "+info.Name,
				fmt.Sprintf("Entry: 0x%08x (%s)", info.EntryPoint, modeName(info.Mode)),
			)
		}
		if line := widescreenFallbackLine(core); line != "" {
			lines = append(lines, line)
		}
		return frontend.ToolSnapshot{
			Title: "Debugger",
			Lines: lines,
		}, nil
	default:
		return frontend.ToolSnapshot{}, fmt.Errorf(
			"aram-core does not expose a checked %s service yet",
			kind,
		)
	}
}

func (backend *Backend) ExecuteToolAction(
	ctx context.Context,
	request frontend.ToolRequest,
) (frontend.ToolSnapshot, error) {
	switch request.Kind {
	case frontend.ToolCheats:
		return backend.executeCheatAction(ctx, request)
	case frontend.ToolMemory:
		return backend.executeMemoryAction(ctx, request)
	default:
		return frontend.ToolSnapshot{}, fmt.Errorf(
			"aram-core does not expose %s actions yet",
			request.Kind,
		)
	}
}

func (backend *Backend) Close() error {
	backend.operationMu.Lock()
	defer backend.operationMu.Unlock()

	backend.mu.RLock()
	machine := backend.machine
	sourceFile := backend.sourceFile
	closingHash := backend.input.SHA256
	backend.mu.RUnlock()
	if machine != nil {
		// Keep the machine, input identity, and source open until saving succeeds
		// so callers can fix the storage problem and retry Close or export a save.
		if err := backend.persistSaveData(machine, closingHash); err != nil {
			return err
		}
	}
	backend.network.Close()
	backend.mu.Lock()
	backend.machine = nil
	backend.pendingSMS = pendingVirtualSMS{}
	backend.sourceFile = nil
	backend.source = aramcore.Source{}
	backend.input = frontend.InputInfo{}
	backend.runRequested = false
	backend.lastFrameHash = 0
	backend.lastFramePixels = nil
	backend.lastPresentation = 0
	backend.frameSequence = 0
	backend.cheats = nil
	backend.invalidateMemoryTool()
	backend.cheatUnavailable = ""
	backend.cheatImported = false
	backend.cheatCatalogSource = ""
	backend.cheatIdentity = ""
	backend.cheatApplyWarning = ""
	backend.imageSHA256 = ""
	backend.mu.Unlock()

	var errs []error
	if machine != nil {
		errs = append(errs, machine.Close())
	}
	if sourceFile != nil {
		errs = append(errs, sourceFile.Close())
	}
	return errors.Join(errs...)
}

func (backend *Backend) currentMachine() aramcore.Machine {
	backend.mu.RLock()
	defer backend.mu.RUnlock()
	return backend.machine
}

func (backend *Backend) runningRequested() bool {
	backend.mu.RLock()
	defer backend.mu.RUnlock()
	return backend.runRequested
}

func (backend *Backend) setRunRequested(requested bool) {
	backend.mu.Lock()
	backend.runRequested = requested
	backend.mu.Unlock()
}

func machineCanContinue(state aramcore.State) bool {
	return state == aramcore.StateReady ||
		state == aramcore.StateRunning ||
		state == aramcore.StatePaused
}

func (backend *Backend) saveState(slot int) error {
	machine := backend.currentMachine()
	if machine == nil {
		return errors.New("no machine is loaded")
	}
	path, err := backend.statePath(slot)
	if err != nil {
		return err
	}
	header := stateHeader{
		Schema:      stateSchemaVersion,
		InputSHA256: backend.input.SHA256,
		ProfileID:   backend.input.ProfileID,
		Backend:     backend.BackendName(),
	}
	if pending := backend.pendingSMS; pending.sequence != 0 {
		if outbox, ok := machine.(aramcore.ExternalRequestMachine); ok {
			if head := outbox.ExternalRequests(); len(head) != 0 && head[0].Sequence == pending.sequence {
				header.OutgoingSMS = &pending.savedSMSAttempt
			}
		}
	}
	headerData, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if len(headerData) > maxStateHeaderSize {
		return errors.New("state header exceeds the safety limit")
	}

	temporary, err := os.CreateTemp(filepath.Dir(path), "state-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	committed := false
	defer func() {
		if !committed {
			_ = temporary.Close()
			_ = os.Remove(temporaryPath)
		}
	}()
	if _, err := temporary.Write(stateMagic); err != nil {
		return err
	}
	if err := binary.Write(temporary, binary.LittleEndian, uint32(len(headerData))); err != nil {
		return err
	}
	if _, err := temporary.Write(headerData); err != nil {
		return err
	}
	if err := machine.SaveState(temporary); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := replaceFileCrashSafely(temporaryPath, path); err != nil {
		return err
	}
	committed = true
	return backend.persistSaveData(machine, backend.currentInputHash())
}

func (backend *Backend) loadState(slot int) error {
	machine := backend.currentMachine()
	if machine == nil {
		return errors.New("no machine is loaded")
	}
	path, err := backend.statePath(slot)
	if err != nil {
		return err
	}
	file, err := savefile.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	magic := make([]byte, len(stateMagic))
	if _, err := io.ReadFull(file, magic); err != nil {
		return fmt.Errorf("read state magic: %w", err)
	}
	if !bytes.Equal(magic, stateMagic) {
		return errors.New("state file has invalid magic")
	}
	var headerSize uint32
	if err := binary.Read(file, binary.LittleEndian, &headerSize); err != nil {
		return fmt.Errorf("read state header size: %w", err)
	}
	if headerSize == 0 || headerSize > maxStateHeaderSize {
		return errors.New("state header size is invalid")
	}
	headerData := make([]byte, headerSize)
	if _, err := io.ReadFull(file, headerData); err != nil {
		return fmt.Errorf("read state header: %w", err)
	}
	var header stateHeader
	if err := json.Unmarshal(headerData, &header); err != nil {
		return fmt.Errorf("decode state header: %w", err)
	}
	if err := backend.validateStateHeader(header); err != nil {
		return err
	}
	if err := machine.LoadState(file); err != nil {
		return err
	}
	backend.restoreSMSAttempt(header.OutgoingSMS)
	return nil
}

func (backend *Backend) statePath(slot int) (string, error) {
	if slot < 0 || slot > 9 {
		return "", fmt.Errorf("state slot %d is outside 0-9", slot)
	}
	backend.mu.RLock()
	root := backend.stateRoot
	hash := backend.input.SHA256
	backend.mu.RUnlock()
	if root == "" {
		configRoot, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(configRoot, "ARAM", "states")
	}
	if hash == "" {
		return "", errors.New("loaded input has no SHA-256 identity")
	}
	directory := filepath.Join(root, hash)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(directory, fmt.Sprintf("slot-%d.aramstate", slot)), nil
}

func (backend *Backend) validateStateHeader(header stateHeader) error {
	backend.mu.RLock()
	input := backend.input
	backend.mu.RUnlock()
	switch {
	case header.Schema != stateSchemaVersion:
		return fmt.Errorf("state schema %d is unsupported", header.Schema)
	case header.InputSHA256 != input.SHA256:
		return errors.New("state belongs to a different input hash")
	case header.ProfileID != input.ProfileID:
		return errors.New("state belongs to a different compatibility profile")
	case header.Backend != backend.BackendName():
		return errors.New("state belongs to a different backend")
	default:
		return header.OutgoingSMS.validate()
	}
}

type stateHeader struct {
	Schema      int              `json:"schema"`
	InputSHA256 string           `json:"input_sha256"`
	ProfileID   string           `json:"profile_id"`
	Backend     string           `json:"backend"`
	OutgoingSMS *savedSMSAttempt `json:"outgoing_sms,omitempty"`
}

func replaceFileCrashSafely(temporaryPath, targetPath string) error {
	return savefile.Replace(temporaryPath, targetPath)
}

func frameFingerprint(frame image.Image) uint64 {
	hash := fnv.New64a()
	bounds := frame.Bounds()
	_ = binary.Write(hash, binary.LittleEndian, int64(bounds.Dx()))
	_ = binary.Write(hash, binary.LittleEndian, int64(bounds.Dy()))
	if rgba, ok := frame.(*image.RGBA); ok {
		rowBytes := bounds.Dx() * 4
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			offset := rgba.PixOffset(bounds.Min.X, y)
			_, _ = hash.Write(rgba.Pix[offset : offset+rowBytes])
		}
		return hash.Sum64()
	}
	var pixel [8]byte
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := frame.At(x, y).RGBA()
			binary.LittleEndian.PutUint16(pixel[0:2], uint16(r))
			binary.LittleEndian.PutUint16(pixel[2:4], uint16(g))
			binary.LittleEndian.PutUint16(pixel[4:6], uint16(b))
			binary.LittleEndian.PutUint16(pixel[6:8], uint16(a))
			_, _ = hash.Write(pixel[:])
		}
	}
	return hash.Sum64()
}

func backendError(kind frontend.FailureKind, err error) error {
	return &frontend.BackendError{
		Kind:    kind,
		Backend: "aram-core",
		Reason:  err.Error(),
		Err:     err,
	}
}

func classifyMachineError(machine aramcore.Machine, err error) frontend.FailureKind {
	if errors.Is(err, aramcore.ErrBackendUnavailable) {
		return frontend.FailureBackendUnavailable
	}
	if errors.Is(err, cpu.ErrUnsupportedInstruction) ||
		errors.Is(err, cpu.ErrInvalidAddress) ||
		errors.Is(err, cpu.ErrPermissionDenied) {
		return frontend.FailureGuestFaulted
	}
	if machine != nil && machine.State() == aramcore.StateFaulted {
		return frontend.FailureGuestFaulted
	}
	return frontend.FailureUnknown
}

func classifyFactoryError(err error, sourceFormat string) frontend.FailureKind {
	switch {
	case errors.Is(err, aramcore.ErrBackendUnavailable):
		return frontend.FailureBackendUnavailable
	case errors.Is(err, application.ErrUnsupportedSource):
		return frontend.FailureUnsupportedProfile
	case errors.Is(err, loader.ErrNoContainerRecords):
		if sourceFormat != string(loader.KindDAT) &&
			sourceFormat != string(loader.KindEADS) {
			return frontend.FailureUnsupportedProfile
		}
		return frontend.FailureMalformedInput
	default:
		return frontend.FailureMalformedInput
	}
}

// widescreenFallbackLine tells the debugger tool that the core put a widened
// title back at its native width on its own, and why, or is empty.
func widescreenFallbackLine(machine aramcore.Machine) string {
	provider, ok := machine.(interface{ WidescreenFault() string })
	if !ok {
		return ""
	}
	fault := provider.WidescreenFault()
	if fault == "" {
		return ""
	}
	return "Widescreen: native width, centred; the title " + fault
}

func modeName(mode cpu.Mode) string {
	if mode == cpu.ModeThumb {
		return "Thumb"
	}
	return "ARM"
}

func displayName(request frontend.OpenRequest) string {
	if request.DisplayName != "" {
		return request.DisplayName
	}
	if request.Path != "" {
		return filepath.Base(request.Path)
	}
	return "document"
}

func emptyFallback(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
