package integration

import (
	"image"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
)

func factoryWidening(t *testing.T, backend *Backend) (int, image.Point) {
	t.Helper()
	factory, ok := backend.factoryForCreate().(application.Factory)
	if !ok {
		t.Fatal("default factory is not application.Factory")
	}
	return factory.GuestWidthOverride, factory.GuestAspect
}

// The frontend's screen-shape choice reaches the core factory as an aspect, so
// the core can measure each title's width from its own native height.
func TestDisplayAspectReachesApplicationFactory(t *testing.T) {
	t.Setenv("ARAM_FB_WIDTH", "")
	t.Setenv("ARAM_FB_HEIGHT", "")
	backend := NewBackend(nil)
	if width, aspect := factoryWidening(t, backend); width != 0 || aspect != (image.Point{}) {
		t.Fatalf("unconfigured widening = %d %v, want native", width, aspect)
	}

	if err := backend.ConfigureDisplay(frontend.DisplaySettings{AspectX: 16, AspectY: 9}); err != nil {
		t.Fatal(err)
	}
	if width, aspect := factoryWidening(t, backend); width != 0 || aspect != image.Pt(16, 9) {
		t.Fatalf("16:9 widening = %d %v", width, aspect)
	}

	if err := backend.ConfigureDisplay(frontend.DisplaySettings{Width: 480, Height: 320}); err != nil {
		t.Fatal(err)
	}
	if width, aspect := factoryWidening(t, backend); width != 480 || aspect != (image.Point{}) {
		t.Fatalf("pixel widening = %d %v", width, aspect)
	}

	if err := backend.ConfigureDisplay(frontend.DisplaySettings{}); err != nil {
		t.Fatal(err)
	}
	if width, aspect := factoryWidening(t, backend); width != 0 || aspect != (image.Point{}) {
		t.Fatalf("cleared widening = %d %v", width, aspect)
	}
}

func TestConfigureDisplayRejectsHalfAnAspect(t *testing.T) {
	backend := NewBackend(nil)
	for _, settings := range []frontend.DisplaySettings{
		{AspectX: 16},
		{AspectY: 9},
		{AspectX: -16, AspectY: 9},
		{AspectX: 5000, AspectY: 9},
	} {
		if err := backend.ConfigureDisplay(settings); err == nil {
			t.Fatalf("ConfigureDisplay(%+v) accepted", settings)
		}
	}
}
