package kernel

import "golang.org/x/sys/cpu"

//go:noescape
func dotSIMD(a, b *int8, n int) int32

func Dot(a, b []int8) int32 {
	if len(a) != len(b) {
		panic("mismatched dot-product lengths")
	}
	if len(a) > 0 && len(a)%16 == 0 && cpu.ARM64.HasASIMDDP {
		return dotSIMD(&a[0], &b[0], len(a))
	}
	return dotPortable(a, b)
}
