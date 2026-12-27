//go:build windows

package windows

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The service runs as LocalSystem. User installations and explicit custom
// configurations also need access for the interactive account.
func configDescriptor(machine bool) (*windows.SECURITY_DESCRIPTOR, error) {
	sddl := "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
	if !machine {
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			return nil, err
		}
		sddl += "(A;;FA;;;" + user.User.Sid.String() + ")"
	}
	return windows.SecurityDescriptorFromString(sddl)
}

// Create the file with a protected DACL before writing any secrets. Windows
// ignores the Unix permission bits passed to os.CreateTemp.
func (a *Adapter) CreateConfigTemp(path string) (*os.File, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	machine := a.systemInstall() && strings.EqualFold(full, a.DefaultEnvFile())
	sd, err := configDescriptor(machine)
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	tmp := filepath.Join(filepath.Dir(full), ".runbox-"+rand.Text()+".tmp")
	name, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), tmp), nil
}

// Re-protect legacy managed files in place, including upgrades that do not
// otherwise rewrite the configuration. Never change permissions via links.
func (a *Adapter) ProtectConfig(path string) error {
	if !strings.EqualFold(filepath.Clean(path), a.DefaultEnvFile()) || (!a.systemInstall() && !a.userInstall()) {
		return nil
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.WRITE_DAC|windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open configuration for ACL update: %w", err)
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return fmt.Errorf("check configuration file links: %w", err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.NumberOfLinks != 1 {
		return fmt.Errorf("expected a regular, unlinked configuration file: %s", path)
	}
	sd, err := configDescriptor(a.systemInstall())
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("set configuration DACL: %w", err)
	}
	return nil
}
