package redact

import (
	"strings"
	"testing"
)

func TestSecretFilterFragments(t *testing.T) {
	f := NewSecretFilter(append([]string{"123", "123456", "4567", "密码"}, SecretLiterals([]byte("----BEGIN----\nPAYLOAD\n----END----\n"))...))
	for _, input := range []string{"x1234567!", "x密码!", "xPAYLOAD!", "x123!", "x4567!"} {
		for i := 0; i <= len(input); i++ {
			var s SecretStream
			a := s.Push(f, []byte(input[:i]), false)
			b := s.Push(f, []byte(input[i:]), true)
			got := strings.ReplaceAll(string(a)+string(b), secretMask, "")
			if got != "x!" {
				t.Fatalf("fragment at %d: unexpected visible bytes", i)
			}
		}
	}
	var s SecretStream
	if string(s.Push(f, []byte("safe12"), false)) != "safe" {
		t.Fatal("possible prefix escaped")
	}
	if string(s.Push(NewSecretFilter([]string{"other"}), []byte("next"), true)) != secretMask+"next" {
		t.Fatal("policy switch lost protection")
	}
	var interrupted SecretStream
	interrupted.Push(f, []byte("12"), false)
	if string(interrupted.Finish(f, false)) != secretMask {
		t.Fatal("interrupted prefix was released")
	}
	var rotation SecretStream
	rotation.Push(f, []byte("1234"), false)
	if got := rotation.Push(NewSecretFilter([]string{"123456", "new"}), []byte("56!"), true); strings.Contains(string(got), "56") {
		t.Fatal("rotation leaked the rest of a secret")
	}
	if got := f.Mask("----BEGIN----\r\nPAYLOAD\r\n----END----\r\n"); strings.Contains(got, "PAYLOAD") {
		t.Fatal("PEM body visible")
	}
	if LockedSecretFilter().Mask("anything") != secretMask {
		t.Fatal("locked filter exposed input")
	}
}
