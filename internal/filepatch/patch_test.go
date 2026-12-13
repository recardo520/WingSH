package filepatch

import "testing"

func TestExactPatch(t *testing.T) {
	v, e := Apply("one\ntwo\nthree\n", "--- a\n+++ b\n@@ -1,3 +1,3 @@\n one\n-two\n+new\n three\n")
	if e != nil || v != "one\nnew\nthree\n" {
		t.Fatal(v, e)
	}
	if _, e = Apply("different\n", "@@ -1 +1 @@\n-one\n+two\n"); e == nil {
		t.Fatal("fuzzy patch accepted")
	}
	if _, e = Apply("one\n", "@@ -1 +1 @@\n-one\n+two\n--- another\n+++ another\n"); e == nil {
		t.Fatal("multiple files accepted")
	}
}
