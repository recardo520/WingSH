package output

import "testing"

func TestUTF8AcrossEventsAndInvalidFinalBytes(t *testing.T) {
	d := &Decoder{}
	b := []byte("中文")
	a, bad := d.Write(b[:2])
	if a != "" || bad {
		t.Fatalf("partial %q %v", a, bad)
	}
	a, bad = d.Write(b[2:])
	if a != "中文" || bad {
		t.Fatalf("continued %q %v", a, bad)
	}
	if text, bad := d.Finish(); text != "" || bad {
		t.Fatal("valid data marked invalid")
	}
	if text, bad := d.Write([]byte{255}); text != "�" || !bad {
		t.Fatal("invalid byte not reported")
	}
	d.Write([]byte{0xe4})
	if text, bad := d.Finish(); text != "�" || !bad {
		t.Fatal("incomplete final character not reported")
	}
}
