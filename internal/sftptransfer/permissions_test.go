package sftptransfer

import "testing"

func TestWindowsSegments(t *testing.T) {
	for _, name := range []string{"NUL", "nul.tar.gz", "CON.backup.txt", "COM¹.txt", "COM².tar.gz", "COM³", "LPT¹", "LPT².log", "LPT³.txt", "trailing.", "trailing ", "a:b"} {
		t.Run(name, func(t *testing.T) {
			if err := validateLocalSegment(name, true); err == nil {
				t.Fatalf("accepted Windows reserved/invalid name %q", name)
			}
		})
	}
	for _, name := range []string{"archive.tar.gz", "config.backup.txt", "COM10.txt", "LPT10.log", "console.txt"} {
		if err := validateLocalSegment(name, true); err != nil {
			t.Fatalf("rejected normal Windows name %q: %v", name, err)
		}
	}
	for _, name := range []string{"NUL.tar.gz", "CON.backup.txt", "COM¹.txt", "LPT².log"} {
		if err := validateLocalSegment(name, false); err != nil {
			t.Fatalf("applied Windows device rules on another platform: %q: %v", name, err)
		}
	}
}
func TestConservativeFilePermissions(t *testing.T) {
	// Verify conservative fallback when POSIX source permissions are unavailable.
	if got := conservativeNewFileMode(0666, false); got != 0600 {
		t.Fatalf("non-POSIX source must default to 0600, got %04o", got)
	}
	if got := conservativeNewFileMode(0, true); got != 0600 {
		t.Fatalf("zero source mode must default to 0600, got %04o", got)
	}

}
