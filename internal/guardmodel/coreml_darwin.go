//go:build darwin && arm64 && cgo

package guardmodel

/*
#cgo CFLAGS: -mmacosx-version-min=13.0
#cgo LDFLAGS: -framework Foundation -framework CoreML
#include <stdlib.h>
int wingsh_ml_compile(const char *source, const char *destination, char **reason);
void *wingsh_ml_open(const char *path);
void wingsh_ml_close(void *model);
int wingsh_ml_predict(void *model, const int *ids, int count, float *logits);
*/
import "C"

import (
	"fmt"
	"unsafe"
)

type nativeModel struct{ handle unsafe.Pointer }

func nativeAvailable() bool { return true }
func nativeCompile(source, destination string) error {
	s, d := C.CString(source), C.CString(destination)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(d))
	var reason *C.char
	if C.wingsh_ml_compile(s, d, &reason) != 0 {
		if reason != nil {
			defer C.free(unsafe.Pointer(reason))
			return fmt.Errorf("Core ML compilation failed: %s", C.GoString(reason))
		}
		return fmt.Errorf("Core ML compilation failed")
	}
	return nil
}
func nativeOpen(path string) (*nativeModel, error) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	h := C.wingsh_ml_open(p)
	if h == nil {
		return nil, fmt.Errorf("Core ML loading failed")
	}
	return &nativeModel{h}, nil
}
func (m *nativeModel) close() {
	if m.handle != nil {
		C.wingsh_ml_close(m.handle)
		m.handle = nil
	}
}
func (m *nativeModel) logits(ids []int) ([]float32, error) {
	input := make([]C.int, len(ids))
	for i, id := range ids {
		input[i] = C.int(id)
	}
	out := make([]float32, len(ids)*classes)
	if C.wingsh_ml_predict(m.handle, &input[0], C.int(len(ids)), (*C.float)(unsafe.Pointer(&out[0]))) != 0 {
		return nil, fmt.Errorf("Core ML inference failed")
	}
	return out, nil
}
