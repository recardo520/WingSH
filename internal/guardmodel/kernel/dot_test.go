package kernel

import "testing"

func TestIntegerDotMatchesPortable(t *testing.T) {
	for _, n := range []int{0, 4, 16, 32, 384, 1536} {
		a, b := make([]int8, n), make([]int8, n)
		for i := range n {
			a[i] = int8(i*37 + 128)
			b[i] = int8(i*19 + 255)
		}
		if got, want := Dot(a, b), dotPortable(a, b); got != want {
			t.Fatalf("%d elements: %d != %d", n, got, want)
		}
	}
}
