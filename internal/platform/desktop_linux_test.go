package platform

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

func privateTestBus(t *testing.T) *dbus.Conn {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon is needed for a private test bus")
	}
	cmd := exec.CommandContext(t.Context(), "dbus-daemon", "--session", "--nofork", "--nopidfile", "--print-address=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	address = strings.TrimSpace(address)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", address)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

type testLoginManager struct {
	mu    sync.Mutex
	deny  bool
	read  *os.File
	write *os.File
	count int
	what  string
	mode  string
}

func (m *testLoginManager) Inhibit(what, who, why, mode string) (dbus.UnixFD, *dbus.Error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deny {
		return 0, dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", []any{"inhibit denied"})
	}
	r, w, err := os.Pipe()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	m.read, m.write, m.what, m.mode = r, w, what, mode
	m.count++
	return dbus.UnixFD(w.Fd()), nil
}

func TestLinuxSleepInhibitorLifecycleAndLoss(t *testing.T) {
	conn := privateTestBus(t)
	m := &testLoginManager{}
	if err := conn.Export(m, "/org/freedesktop/login1", "org.freedesktop.login1.Manager"); err != nil {
		t.Fatal(err)
	}
	if reply, err := conn.RequestName("org.freedesktop.login1", dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal(reply, err)
	}
	guard := SleepGuard()
	t.Cleanup(func() { _ = guard(false) })
	if err := guard(true); err != nil {
		t.Fatal(err)
	}
	if err := guard(true); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	if m.count != 1 || m.what != "idle:sleep" || m.mode != "block" {
		t.Errorf("wrong inhibitor request: %d %q %q", m.count, m.what, m.mode)
	}
	r, w := m.read, m.write
	m.mu.Unlock()
	defer r.Close()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := guard(false); err != nil {
		t.Fatal(err)
	}
	if err := guard(false); err != nil {
		t.Fatal(err)
	}
	if err := r.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := r.Read(b[:]); err != io.EOF {
		t.Fatal("inhibitor descriptor leaked after release", err)
	}
	if err := guard(true); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	r, w = m.read, m.write
	m.mu.Unlock()
	defer w.Close()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := guard(true); err == nil {
		t.Fatal("lost logind inhibitor was reported as held")
	}
	m.mu.Lock()
	m.deny = true
	m.mu.Unlock()
	if err := guard(true); err == nil || !strings.Contains(err.Error(), "inhibit denied") {
		t.Fatal("authorization failure was hidden", err)
	}
}

func TestLinuxWindowHidingRequiresTrayHost(t *testing.T) {
	conn := privateTestBus(t)
	if CanHideWindow() {
		t.Fatal("window would hide without a watcher")
	}
	props, err := prop.Export(conn, "/StatusNotifierWatcher", prop.Map{
		"org.kde.StatusNotifierWatcher": {
			"IsStatusNotifierHostRegistered": {Value: false, Emit: prop.EmitTrue},
			"RegisteredStatusNotifierItems":  {Value: []string{}, Emit: prop.EmitTrue},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply, err := conn.RequestName("org.kde.StatusNotifierWatcher", dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal(reply, err)
	}
	if CanHideWindow() {
		t.Fatal("watcher without a host cannot restore the window")
	}
	props.SetMust("org.kde.StatusNotifierWatcher", "IsStatusNotifierHostRegistered", true)
	if CanHideWindow() {
		t.Fatal("window would hide before its own tray registered")
	}
	itemName := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	if reply, err := conn.RequestName(itemName, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal(reply, err)
	}
	props.SetMust("org.kde.StatusNotifierWatcher", "RegisteredStatusNotifierItems", []string{itemName + "/StatusNotifierItem"})
	if !CanHideWindow() {
		t.Fatal("usable tray host not detected")
	}
	props.SetMust("org.kde.StatusNotifierWatcher", "IsStatusNotifierHostRegistered", false)
	if CanHideWindow() {
		t.Fatal("lost tray host was cached as available")
	}
}
