package integration

import (
	"strings"
	"testing"

	aramcore "github.com/mirusu400/aram-core/core"
)

type widescreenFaultMachine struct {
	aramcore.Machine
	fault string
}

func (m widescreenFaultMachine) WidescreenFault() string { return m.fault }

func TestDebuggerNamesAWidescreenFallback(t *testing.T) {
	if line := widescreenFallbackLine(widescreenFaultMachine{}); line != "" {
		t.Fatalf("line without a fallback = %q", line)
	}
	if line := widescreenFallbackLine(nil); line != "" {
		t.Fatalf("line for a machine without the report = %q", line)
	}
	line := widescreenFallbackLine(widescreenFaultMachine{
		fault: "let an exception escape: java/lang/ArrayIndexOutOfBoundsException, in a 568-pixel widescreen frame",
	})
	if !strings.HasPrefix(line, "Widescreen: native width") || !strings.Contains(line, "568-pixel") {
		t.Fatalf("line with a fallback = %q", line)
	}
}
