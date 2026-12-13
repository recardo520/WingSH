//go:build !darwin || !arm64 || !cgo

package guardmodel

import "fmt"

type nativeModel struct{}

func nativeAvailable() bool              { return false }
func nativeCompile(string, string) error { return fmt.Errorf("Core ML unavailable on this build") }
func nativeOpen(string) (*nativeModel, error) {
	return nil, fmt.Errorf("Core ML unavailable on this build")
}
func (m *nativeModel) close() {}
func (m *nativeModel) logits([]int) ([]float32, error) {
	return nil, fmt.Errorf("Core ML unavailable on this build")
}
