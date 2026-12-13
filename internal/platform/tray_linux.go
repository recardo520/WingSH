package platform

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
)

// CanHideWindow checks the current tray host on every close, including after a
// desktop shell restart. A watcher without a registered host cannot restore us.
func CanHideWindow() bool {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	var properties map[string]dbus.Variant
	err = conn.Object("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher").CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", dbus.FlagNoAutoStart, "org.kde.StatusNotifierWatcher").Store(&properties)
	if err != nil {
		return false
	}
	host, ok := properties["IsStatusNotifierHostRegistered"].Value().(bool)
	if !ok || !host {
		return false
	}
	items, ok := properties["RegisteredStatusNotifierItems"].Value().([]string)
	if !ok {
		return false
	}
	// Wails 3.1 registers its first tray under this name and object path. Check
	// our item as well: a working host cannot restore a failed tray registration.
	name := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	var owner string
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", dbus.FlagNoAutoStart, name).Store(&owner); err != nil {
		return false
	}
	for _, item := range items {
		if item == owner+"/StatusNotifierItem" || item == name+"/StatusNotifierItem" {
			return true
		}
	}
	return false
}
