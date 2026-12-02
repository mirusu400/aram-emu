package systemintegration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"sync"

	"github.com/mirusu400/aram-core/cpu"
	"github.com/mirusu400/aram-core/firmwareset"
	"github.com/mirusu400/aram-core/loader/motorola"
	"github.com/mirusu400/aram-core/loader/motorola/c215"
	"github.com/mirusu400/aram-core/loader/motorola/v60s"
	"github.com/mirusu400/aram-core/systemmachine"
)

// The backend serializes board execution and lifecycle. The presenter can read
// an immutable frame or the debugger position while the next slice is running.
type motorolaHandset interface {
	ExecutionMode() cpu.Mode
	Controls() []string
	SetKey(string, bool) error
	SaveMedia() ([]byte, error)
	PowerCycle(context.Context, []byte) error
	Close() error
}

type motorolaBoard interface {
	motorolaHandset
	Run(context.Context, uint64) (motorola.BoardResult, error)
	Display() *image.RGBA
}

type motorolaMachine struct {
	board    motorolaBoard
	resetPC  uint32
	elapsed  uint64
	identity systemmachine.Identity
	mu       sync.RWMutex
	position systemmachine.Position
	screen   *image.RGBA
	hash     string
}

type compalMachine struct {
	*motorolaMachine
	handset  *motorola.Board
	inserted bool
}

func newCompalMachine(ctx context.Context, set firmwareset.Set) (*compalMachine, error) {
	b, err := motorola.NewBoardFromSet(ctx, set)
	if err != nil {
		return nil, err
	}
	if err := b.RestartWithOfflineSIM(ctx, true); err != nil {
		b.Close()
		return nil, err
	}
	p := b.Profile()
	m := &motorolaMachine{
		board:   b,
		resetPC: p.EntryAddress,
		identity: systemmachine.Identity{
			Manufacturer:    p.Manufacturer,
			Model:           p.Model,
			FirmwareBuild:   p.Build,
			FirmwareBuildID: p.ID,
			BoardID:         "motorola." + p.Model,
			PlatformID:      "ti.calypso",
			CPU:             b.CPUIdentity(),
		},
		position: systemmachine.Position{PC: p.EntryAddress, Mode: b.ExecutionMode()},
	}
	return &compalMachine{motorolaMachine: m, handset: b, inserted: true}, nil
}

type msmHandset interface {
	motorolaHandset
	Run(context.Context, uint64) (motorola.StartupTrace, error)
	Screen() *image.RGBA
	PixelWrites() uint64
	CPUIdentity() cpu.Identity
}

type msmBoard struct{ msmHandset }

func (b msmBoard) Display() *image.RGBA { return b.Screen() }
func (b msmBoard) Run(ctx context.Context, budget uint64) (motorola.BoardResult, error) {
	trace, err := b.msmHandset.Run(ctx, budget)
	return motorola.BoardResult{StartupTrace: trace, PixelWrites: b.PixelWrites()}, err
}

func newMSMMachine(board msmHandset, entry uint32, id systemmachine.Identity) *motorolaMachine {
	id.PlatformID = "qualcomm.msm"
	id.CPU = board.CPUIdentity()
	return &motorolaMachine{board: msmBoard{board}, resetPC: entry, identity: id,
		position: systemmachine.Position{PC: entry, Mode: board.ExecutionMode()}}
}

func newC215Machine(ctx context.Context, set firmwareset.Set) (*motorolaMachine, error) {
	board, err := c215.NewBoard(ctx, set, c215.EmulatedRevision)
	if err != nil {
		return nil, err
	}
	p := board.Profile()
	return newMSMMachine(board, p.LoadAddress+p.ResetVectorOffset, systemmachine.Identity{
		Manufacturer: p.Manufacturer, Model: p.Model, FirmwareBuild: p.Build, FirmwareBuildID: p.ID, BoardID: "motorola.C215",
	}), nil
}

func newV60sMachine(ctx context.Context, set firmwareset.Set) (*motorolaMachine, error) {
	board, err := v60s.NewBoard(ctx, set)
	if err != nil {
		return nil, err
	}
	p := board.Profile()
	return newMSMMachine(board, p.ResetAddress, systemmachine.Identity{
		Manufacturer: p.Manufacturer, Model: p.Model, FirmwareBuild: p.Build, FirmwareBuildID: p.ID, BoardID: "motorola.V60s",
	}), nil
}

func (m *motorolaMachine) Identity() systemmachine.Identity { return m.identity }
func (m *motorolaMachine) Position() systemmachine.Position {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.position
}

func (m *motorolaMachine) Controls() []string { return m.board.Controls() }
func (m *motorolaMachine) SetKey(control string, pressed bool) error {
	return m.board.SetKey(control, pressed)
}
func (m *motorolaMachine) inputTicks() uint64            { return m.elapsed }
func (m *motorolaMachine) SetTouch(int, int, bool) error { return systemmachine.ErrUnsupportedControl }
func (m *motorolaMachine) Stop() error                   { return nil }

func (m *motorolaMachine) Run(ctx context.Context, budget uint64) cpu.Result {
	r, err := m.board.Run(ctx, budget)
	if err != nil {
		return cpu.Result{Reason: cpu.StopFault, PC: m.Position().PC, Err: err}
	}
	screen := r.Screen
	if screen == nil {
		screen = m.board.Display()
	}
	var hash string
	if screen != nil {
		digest := sha256.Sum256(screen.Pix)
		hash = hex.EncodeToString(digest[:])
	}
	m.mu.Lock()
	m.elapsed += r.Elapsed
	m.position.Instructions += r.CPU.Instructions
	m.position.PC = r.CPU.PC
	m.position.Mode = m.board.ExecutionMode()
	m.screen, m.hash = screen, hash
	m.mu.Unlock()
	return r.CPU
}

func (m *motorolaMachine) Framebuffer() image.Image {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.screen == nil {
		return nil
	}
	return m.screen
}

func (m *motorolaMachine) FrameSHA256() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.hash
}

func (m *motorolaMachine) PowerCycle() error { return m.coldBoot(nil) }
func (m *motorolaMachine) SaveMedia() (systemmachine.MediaState, error) {
	state, err := m.board.SaveMedia()
	if err != nil {
		return systemmachine.MediaState{}, err
	}
	return systemmachine.MediaState{FirmwareBuildID: m.identity.FirmwareBuildID, Flash: state}, nil
}

func (m *motorolaMachine) LoadMedia(state systemmachine.MediaState) error {
	if state.FirmwareBuildID != m.identity.FirmwareBuildID || len(state.Flash) == 0 || len(state.NAND) != 0 || len(state.SecondaryFlash) != 0 || len(state.OneNANDSpare) != 0 {
		return errors.New("persistent media does not match this Motorola board")
	}
	return m.coldBoot(state.Flash)
}

func (m *motorolaMachine) coldBoot(media []byte) error {
	if err := m.board.PowerCycle(context.Background(), media); err != nil {
		return err
	}
	m.resetPresentation()
	return nil
}

func (m *compalMachine) OfflineSIM() (bool, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.inserted, true
}

func (m *compalMachine) RestartWithOfflineSIM(ctx context.Context, inserted bool) error {
	if err := m.handset.RestartWithOfflineSIM(ctx, inserted); err != nil {
		return err
	}
	m.mu.Lock()
	m.inserted = m.handset.OfflineSIM()
	m.resetPresentationLocked()
	m.mu.Unlock()
	return nil
}

func (m *motorolaMachine) resetPresentation() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetPresentationLocked()
}

func (m *motorolaMachine) resetPresentationLocked() {
	m.position = systemmachine.Position{PC: m.resetPC, Mode: m.board.ExecutionMode()}
	m.elapsed = 0
	m.screen, m.hash = nil, ""
}

func (m *motorolaMachine) Close() error { return m.board.Close() }
