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
	"github.com/mirusu400/aram-core/systemmachine"
)

// The backend serializes board execution and lifecycle. The presenter can read
// an immutable frame or the debugger position while the next slice is running.
type compalMachine struct {
	board    *motorola.Board
	elapsed  uint64
	inserted bool
	identity systemmachine.Identity
	mu       sync.RWMutex
	position systemmachine.Position
	screen   *image.RGBA
	hash     string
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
	return &compalMachine{
		board: b, inserted: true,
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
	}, nil
}

func (m *compalMachine) Identity() systemmachine.Identity { return m.identity }
func (m *compalMachine) Position() systemmachine.Position {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.position
}

func (m *compalMachine) Controls() []string { return m.board.Controls() }
func (m *compalMachine) SetKey(control string, pressed bool) error {
	return m.board.SetKey(control, pressed)
}
func (m *compalMachine) inputTicks() uint64            { return m.elapsed }
func (m *compalMachine) SetTouch(int, int, bool) error { return systemmachine.ErrUnsupportedControl }
func (m *compalMachine) Stop() error                   { return nil }

func (m *compalMachine) Run(ctx context.Context, budget uint64) cpu.Result {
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

func (m *compalMachine) Framebuffer() image.Image {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.screen == nil {
		return nil
	}
	return m.screen
}

func (m *compalMachine) FrameSHA256() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.hash
}

func (m *compalMachine) PowerCycle() error { return m.coldBoot(nil) }
func (m *compalMachine) SaveMedia() (systemmachine.MediaState, error) {
	state, err := m.board.SaveMedia()
	if err != nil {
		return systemmachine.MediaState{}, err
	}
	return systemmachine.MediaState{FirmwareBuildID: m.identity.FirmwareBuildID, Flash: state}, nil
}

func (m *compalMachine) LoadMedia(state systemmachine.MediaState) error {
	if state.FirmwareBuildID != m.identity.FirmwareBuildID || len(state.Flash) == 0 || len(state.NAND) != 0 || len(state.SecondaryFlash) != 0 || len(state.OneNANDSpare) != 0 {
		return errors.New("persistent media does not match this Motorola board")
	}
	return m.coldBoot(state.Flash)
}

func (m *compalMachine) coldBoot(media []byte) error {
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
	if err := m.board.RestartWithOfflineSIM(ctx, inserted); err != nil {
		return err
	}
	m.resetPresentation()
	return nil
}

func (m *compalMachine) resetPresentation() {
	m.mu.Lock()
	m.position = systemmachine.Position{PC: m.board.Profile().EntryAddress, Mode: m.board.ExecutionMode()}
	m.elapsed = 0
	m.screen, m.hash = nil, ""
	m.inserted = m.board.OfflineSIM()
	m.mu.Unlock()
}

func (m *compalMachine) Close() error { return m.board.Close() }
