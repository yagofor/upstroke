package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/testonly"
)

// ports counts the places in Windows that name our MIDI port.
func ports(t *testing.T) (n int) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Drivers32`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	names, _ := k.ReadValueNames(0)
	for _, name := range names {
		if v, _, err := k.GetStringValue(name); err == nil && v == brand.ID+"_midi.dll" {
			n++
		}
	}
	return n
}

// TestMIDI changes the computer, so it runs only on GitHub's own machines, where
// E2E_MCP names the MCP server's program. As administrator, Windows does not ask.
func TestMIDI(t *testing.T) {
	server := testonly.Machine(t, "E2E_MCP")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	file := filepath.Join(os.Getenv("SystemRoot"), "System32", brand.ID+"_midi.dll")
	if err := AddMIDI(ctx, server); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil || ports(t) != 1 {
		t.Error("not there:", err, ports(t))
	}
	if err := AddMIDI(ctx, server); err != nil || ports(t) != 1 {
		t.Error("twice:", err, ports(t))
	}
	if err := RemoveMIDI(ctx, server); err != nil || ports(t) != 0 {
		t.Error("still there:", err, ports(t))
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("the file is still there")
	}
}

// Only the server that was built with the app may get administrator rights, and
// nobody can swap it while Windows asks.
func TestHold(t *testing.T) {
	p := filepath.Join(t.TempDir(), "server.exe")
	if err := os.WriteFile(p, []byte("ours"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := serverSum
	defer func() { serverSum = old }()
	sum := sha256.Sum256([]byte("ours"))
	serverSum = hex.EncodeToString(sum[:])
	f, real, err := hold(p)
	if err != nil || filepath.Base(real) != "server.exe" {
		t.Fatal(real, err)
	}
	if os.WriteFile(p, []byte("theirs"), 0o755) == nil || os.Remove(p) == nil || os.Rename(p, p+".old") == nil {
		t.Error("the file could be changed while it was held")
	}
	f.Close()
	if err := os.WriteFile(p, []byte("theirs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := hold(p); err != errChanged {
		t.Error("another file was accepted:", err)
	}
}
