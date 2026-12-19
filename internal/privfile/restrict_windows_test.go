//go:build windows

package privfile

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// TestWriteRestrictsOnWindows: Write leaves a file whose access list is protected, so it inherits
// nothing from its folder, and holds one entry: full access (FA) for the user who wrote it.
func TestWriteRestrictsOnWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := Write(path, []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sd.String(), "D:P(A;;FA;;;"+user.User.Sid.String()+")"; got != want {
		t.Fatalf("access list %s, want %s", got, want)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "{}\n" { //nolint:gosec // G304: the test's own temporary folder
		t.Fatalf("the user cannot read it back: %q, %v", b, err)
	}
}
