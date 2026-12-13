package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivatePathReplacesBroadACLAndProtectsNewChildren(t *testing.T) {
	dir := t.TempDir()
	if err := RestrictPrivatePath(dir, true); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "master.key")
	if err := os.WriteFile(file, []byte("test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	checkPrivateACL(t, file, false)
	// A pre-existing explicit Everyone ACE must also be removed.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if err = RestrictPrivatePath(file, false); err != nil {
		t.Fatal(err)
	}
	checkPrivateACL(t, file, true)
	if err = RestrictPrivatePath(file, true); err == nil {
		t.Fatal("accepted file as private directory")
	}
}

func checkPrivateACL(t *testing.T, path string, protected bool) {
	t.Helper()
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 || !strings.Contains(sd.String(), ";;;"+user.User.Sid.String()+")") {
		t.Fatalf("expected only current user in ACL: %s, %v", sd.String(), err)
	}
	control, _, err := sd.Control()
	if err != nil || (protected && control&windows.SE_DACL_PROTECTED == 0) {
		t.Fatalf("ACL is not protected: %s, %v", sd.String(), err)
	}
}
