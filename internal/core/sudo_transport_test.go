package core

import (
	"bytes"
	"io"
	"testing"
)

type sudoTestInput struct {
	bytes.Buffer
	closed bool
}

func (w *sudoTestInput) Close() error { w.closed = true; return nil }

func TestSudoTransportSeparatesAuthenticationAndPayload(t *testing.T) {
	for _, nopass := range []bool{false, true} {
		for split := 1; split <= len("authenticate"); split++ {
			input := &sudoTestInput{}
			var errors bytes.Buffer
			calls := 0
			w := &sudoTransport{prompt: []byte("authenticate"), ready: []byte("ready-to-receive"), stdin: input, stderr: &errors,
				authenticate: func(dst io.Writer) error { calls++; _, err := io.WriteString(dst, "synthetic-password\n"); return err },
				deliver:      func(dst io.Writer) error { _, err := io.WriteString(dst, "frozen-payload"); return err },
			}
			if !nopass {
				w.Write([]byte("authenticate")[:split])
				w.Write([]byte("authenticate")[split:])
			}
			for _, b := range []byte("ready-to-receive") {
				if _, err := w.Write([]byte{b}); err != nil {
					t.Fatal(err)
				}
			}
			w.Write([]byte("program stderr"))
			expected := "frozen-payload"
			if !nopass {
				expected = "synthetic-password\n" + expected
			}
			if input.String() != expected || !input.closed || calls != map[bool]int{true: 0, false: 1}[nopass] || errors.String() != "program stderr" {
				t.Fatal("incorrect authentication phases")
			}
		}
	}
	for _, message := range []string{"authenticateauthenticate", "authenticatewrong response"} {
		input := &sudoTestInput{}
		calls, delivered := 0, false
		w := &sudoTransport{prompt: []byte("authenticate"), ready: []byte("ready"), stdin: input, stderr: io.Discard, authenticate: func(io.Writer) error { calls++; return nil }, deliver: func(io.Writer) error { delivered = true; return nil }}
		w.Write([]byte(message))
		if !input.closed || delivered || calls > 1 {
			t.Fatal("unexpected PAM conversation accepted")
		}
	}
}

func TestSudoTransportAllowsStartupMessages(t *testing.T) {
	for _, nopass := range []bool{false, true} {
		for _, prefix := range []string{"first-use sudo lecture\n", "aa startup warning\nr"} {
			input := &sudoTestInput{}
			var stderr bytes.Buffer
			calls := 0
			w := &sudoTransport{prompt: []byte("authenticate"), ready: []byte("ready"), stdin: input, stderr: &stderr,
				authenticate: func(dst io.Writer) error { calls++; _, err := io.WriteString(dst, "synthetic-password\n"); return err },
				deliver:      func(dst io.Writer) error { _, err := io.WriteString(dst, "frozen-payload"); return err },
			}
			for _, b := range []byte(prefix) {
				if _, err := w.Write([]byte{b}); err != nil {
					t.Fatal(err)
				}
			}
			if input.Len() != 0 || input.closed || calls != 0 {
				t.Fatal("startup text released credentials or closed authentication")
			}
			markers := "ready"
			want := "frozen-payload"
			if !nopass {
				markers = "authenticate" + markers
				want = "synthetic-password\n" + want
			}
			for _, b := range []byte(markers + "program stderr") {
				if _, err := w.Write([]byte{b}); err != nil {
					t.Fatal(err)
				}
			}
			if input.String() != want || !input.closed || calls != map[bool]int{true: 0, false: 1}[nopass] || stderr.String() != prefix+"program stderr" {
				t.Fatalf("authentication phases or startup output changed: stderr=%q", stderr.String())
			}
		}
	}
}
