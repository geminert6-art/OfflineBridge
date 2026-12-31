//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"unsafe"

	"offlinebridge/internal/winpath"

	"golang.org/x/sys/windows"
)

func defaults() (string, string, error) {
	// Known-folder APIs respect the user's configured Windows locations.
	local, e := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0x4000)
	if e != nil {
		return "", "", e
	}
	downloads, e := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0x4000)
	if e != nil {
		return "", "", e
	}
	return filepath.Join(local, "OfflineBridge"), filepath.Join(downloads, "OfflineBridge Inbox"), nil
}
func absoluteLaunchDirectory(path string) (string, error) {
	return winpath.AbsoluteLocalDirectory(path)
}
func checkStateDirectoryChain(abs string) error {
	verified, e := winpath.OpenDirectoryChain(abs)
	if e != nil {
		return e
	}
	defer verified.Close()
	want, e := verified.Stat()
	if e != nil {
		return e
	}
	actual, e := os.Open(abs)
	if e != nil {
		return e
	}
	defer actual.Close()
	got, e := actual.Stat()
	if e != nil {
		return e
	}
	if !os.SameFile(want, got) {
		return errors.New("Windows state directory changed during verification")
	}
	// Read owner and DACL from this very directory, not another lookup
	// through a potentially renamed ancestor. No ACLs are rewritten.
	sd, e := windows.GetSecurityInfo(windows.Handle(actual.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return e
	}
	return privateSecurityDescriptor(sd)
}
func lookupDirectoryName(path string) (string, bool, error) {
	// Never touch a link target just to discover whether a child exists.
	// Compare physical volume paths so aliases cannot hide overlap.
	f, e := winpath.OpenDirectoryChain(path)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, e
	}
	defer f.Close()
	n, e := winpath.DirectoryName(f)
	return n, true, e
}
func currentSID() (*windows.SID, error) {
	u, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return nil, e
	}
	return u.User.Sid.Copy()
}
func preparePrivateDir(dir string) error {
	var e error
	dir, e = absoluteLaunchDirectory(dir)
	if e != nil {
		return e
	}
	// Before creating anything, verify the existing prefix without following
	// reparses. The complete chain and the private ACL are checked below.
	if e = winpath.CheckDirectoryChain(dir); errors.Is(e, os.ErrNotExist) {
		if e = os.MkdirAll(filepath.Dir(dir), 0700); e != nil {
			return e
		}
		if e = createPrivateDirectory(dir); e != nil && !errors.Is(e, os.ErrExist) {
			return e
		}
	} else if e != nil {
		return e
	}
	return realDir(dir)
}
func privateCreationDescriptor(directory bool) (*windows.SecurityAttributes, error) {
	sid, e := currentSID()
	if e != nil {
		return nil, e
	}
	// Elevated Windows tokens can default the owner to Administrators.
	// Assign the account SID at creation, independently of the token's
	// default owner. Only this account and SYSTEM get access; directories
	// retain an inheritable policy. Never rewrite a pre-existing object.
	flags := ""
	if directory {
		flags = "OICI"
	}
	sddl := "O:" + sid.String() + "D:P(A;" + flags + ";FA;;;SY)(A;" + flags + ";FA;;;" + sid.String() + ")"
	descriptor, e := windows.SecurityDescriptorFromString(sddl)
	if e != nil {
		return nil, e
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: descriptor}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, nil
}
func createPrivateDirectory(path string) error {
	sa, e := privateCreationDescriptor(true)
	if e != nil {
		return e
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	e = windows.CreateDirectory(p, sa)
	runtime.KeepAlive(sa)
	return e
}
func createPrivateTemp(dir, prefix string) (*os.File, error) {
	sa, e := privateCreationDescriptor(false)
	if e != nil {
		return nil, e
	}
	// CREATE_NEW is atomic and applies the owner/DACL before the first
	// byte is written. A collision is never opened, truncated or modified.
	for i := 0; i < 64; i++ {
		suffix, e := secret(12)
		if e != nil {
			return nil, e
		}
		path := filepath.Join(dir, prefix+suffix)
		p, e := windows.UTF16PtrFromString(path)
		if e != nil {
			return nil, e
		}
		h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		runtime.KeepAlive(sa)
		if errors.Is(e, os.ErrExist) {
			continue
		}
		if e != nil {
			return nil, e
		}
		if e = privateFileHandle(h); e != nil {
			windows.CloseHandle(h)
			_ = os.Remove(path)
			return nil, e
		}
		f := os.NewFile(uintptr(h), path)
		if f == nil {
			windows.CloseHandle(h)
			_ = os.Remove(path)
			return nil, os.ErrInvalid
		}
		return f, nil
	}
	return nil, errors.New("could not create a unique private launcher file")
}
func openPrivateControl(state string) (*os.File, error) {
	return openPrivateFile(filepath.Join(state, controlName))
}
func openPrivateFile(path string) (*os.File, error) {
	abs, e := absoluteLaunchDirectory(path)
	if e != nil {
		return nil, e
	}
	// Open the exact file, without following links or checking a different
	// path after opening. A checked directory handle anchors the lookup.
	parent, e := winpath.OpenDirectoryChain(filepath.Dir(abs))
	if e != nil {
		return nil, e
	}
	defer parent.Close()
	name, e := windows.NewNTUnicodeString(filepath.Base(abs))
	if e != nil {
		return nil, e
	}
	oa := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(parent.Fd()), ObjectName: name,
		Attributes: windows.OBJ_CASE_INSENSITIVE,
	}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	e = windows.NtCreateFile(&h, windows.FILE_GENERIC_READ, &oa, &windows.IO_STATUS_BLOCK{}, nil,
		windows.FILE_ATTRIBUTE_NORMAL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	runtime.KeepAlive(parent)
	if e != nil {
		if status, ok := e.(windows.NTStatus); ok {
			e = status.Errno()
		}
		return nil, e
	}
	if e := privateFileHandle(h); e != nil {
		windows.CloseHandle(h)
		return nil, e
	}
	f := os.NewFile(uintptr(h), abs)
	if f == nil {
		windows.CloseHandle(h)
		return nil, os.ErrInvalid
	}
	return f, nil
}
func privateFileHandle(h windows.Handle) error {
	var info windows.ByHandleFileInformation
	if e := windows.GetFileInformationByHandle(h, &info); e != nil {
		return e
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 || info.NumberOfLinks != 1 {
		return errors.New("unsafe desktop launch file")
	}
	sd, e := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return e
	}
	return privateSecurityDescriptor(sd)
}
func privateACL(path string) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	attr, e := windows.GetFileAttributes(p)
	if e != nil {
		return e
	}
	if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("launcher state may not be a reparse point")
	}
	sd, e := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return e
	}
	return privateSecurityDescriptor(sd)
}
func privateSecurityDescriptor(sd *windows.SECURITY_DESCRIPTOR) error {
	owner, _, e := sd.Owner()
	if e != nil {
		return e
	}
	sid, e := currentSID()
	if e != nil {
		return e
	}
	if owner == nil || !owner.Equals(sid) {
		return errors.New("choose a private folder owned by your Windows account")
	}
	acl, _, e := sd.DACL()
	if e != nil {
		return e
	}
	if acl == nil {
		return errors.New("Windows folder has no private access policy")
	}
	self := false
	for n := uint16(0); n < acl.AceCount; n++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if e = windows.GetAce(acl, uint32(n), &ace); e != nil {
			return e
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			target := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !target.IsValid() {
				return errors.New("invalid Windows access control entry")
			}
			if target.Equals(sid) {
				self = true
				continue
			}
			if target.IsWellKnown(windows.WinLocalSystemSid) || target.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
				continue
			}
			if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 && target.IsWellKnown(windows.WinCreatorOwnerSid) {
				continue
			}
			return errors.New("launcher state must not grant access to other Windows users; choose a new private folder")
		default:
			return errors.New("cannot verify the privacy of this Windows folder's access policy")
		}
	}
	if !self {
		return errors.New("current Windows account lacks a private access entry")
	}
	return nil
}
func checkPrivateRecord(path string, _ os.FileInfo) error {
	f, e := openPrivateFile(path)
	if e != nil {
		return e
	}
	return f.Close()
}
func checkReadyParent(path string, _ os.FileInfo) error { return realDir(path) }
func protectRecord(b []byte) ([]byte, error)            { return dpapiRecord(b, false) }
func unprotectRecord(b []byte) ([]byte, error)          { return dpapiRecord(b, true) }
func dpapiRecord(b []byte, decrypt bool) ([]byte, error) {
	if len(b) == 0 || len(b) > maxControlRecord {
		return nil, errors.New("invalid desktop state size")
	}
	input := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	entropy := []byte("OfflineBridge desktop launch v1")
	aux := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	var e error
	if decrypt {
		e = windows.CryptUnprotectData(&input, nil, &aux, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		e = windows.CryptProtectData(&input, nil, &aux, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	runtime.KeepAlive(b)
	runtime.KeepAlive(entropy)
	if e != nil {
		return nil, errors.New("current-user Windows DPAPI protection failed")
	}
	if out.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	}
	if out.Data == nil || out.Size == 0 || out.Size > maxControlRecord {
		return nil, errors.New("invalid DPAPI result")
	}
	memory := unsafe.Slice(out.Data, int(out.Size))
	result := append([]byte(nil), memory...)
	if decrypt {
		clear(memory)
	}
	return result, nil
}
func openUI(s string) error {
	if !validUIURL(s) {
		return errors.New("invalid local launch address")
	}
	// Only trusted system Program Files paths. Never execute an EXE from
	// Downloads, current working directory, PATH, or a received file.
	for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_ProgramFiles} {
		base, e := windows.KnownFolderPath(folder, 0)
		if e != nil {
			continue
		}
		edge := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
		i, e := os.Stat(edge)
		if e != nil || !i.Mode().IsRegular() {
			continue
		}
		cmd := exec.Command(edge, "--app="+s, "--new-window")
		if e = cmd.Start(); e == nil {
			return cmd.Process.Release()
		}
	}
	verb, _ := windows.UTF16PtrFromString("open")
	address, _ := windows.UTF16PtrFromString(s)
	return windows.ShellExecute(0, verb, address, nil, nil, windows.SW_SHOWNORMAL)
}
func showError(e error, interactive bool) {
	fmt.Fprintln(os.Stderr, "OfflineBridge:", e)
	if !interactive {
		return
	}
	title, _ := windows.UTF16PtrFromString("OfflineBridge")
	text, _ := windows.UTF16PtrFromString("OfflineBridge could not start.\n\n" + e.Error())
	if text != nil {
		_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
	}
}
