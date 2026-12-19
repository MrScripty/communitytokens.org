//go:build windows

package privfile

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// restrict makes f readable and writable by this process's user alone. Windows ignores mode
// 0600, so f gets a protected access list with one entry, full access for the user: it inherits
// nothing from its folder, and administrators and SYSTEM get no entry. An administrator can still
// take ownership of the file, as root can read a 0600 file on macOS and Linux.
func restrict(f *os.File) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("reading this process's user: %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	// By name: f's own handle lacks WRITE_DAC, which a change to the access list needs, and the
	// file's owner may always change it.
	return windows.SetNamedSecurityInfo(f.Name(), windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
