//go:build windows && (amd64 || arm64)

package wasapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessions(t *testing.T) {
	requireHardware(t)
	helper := startToneProcess(t, 440)
	sessions, err := Sessions()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range sessions {
		t.Logf("pid %6d active=%-5v %-30q %s", s.ProcessID, s.Active, filepath.Base(s.Executable), s.Device)
		if s.ProcessID == uint32(helper.Process.Pid) {
			found = true
			if !s.Active {
				t.Error("helper session is not active while it plays")
			}
			if exe, _ := os.Executable(); !strings.EqualFold(s.Executable, exe) {
				t.Errorf("helper executable %q, want %q", s.Executable, exe)
			}
		}
	}
	if !found {
		t.Errorf("no session for the tone helper (pid %d)", helper.Process.Pid)
	}
}
