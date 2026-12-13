//go:build !arm64

package kernel

func Dot(a, b []int8) int32 {
	if len(a) != len(b) {
		panic("mismatched dot-product lengths")
	}
	return dotPortable(a, b)
}
