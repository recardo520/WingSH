package platform

import "testing"

func TestIOPMAssertionLifecycle(t *testing.T) {
	guard := SleepGuard()
	if err := guard(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := guard(false); err != nil {
			t.Error(err)
		}
	})
	if err := guard(true); err != nil {
		t.Fatal(err)
	}
	if err := guard(false); err != nil {
		t.Fatal(err)
	}
	if err := guard(false); err != nil {
		t.Fatal(err)
	}
}
