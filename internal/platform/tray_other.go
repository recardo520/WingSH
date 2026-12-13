//go:build !linux

package platform

func CanHideWindow() bool { return true }
