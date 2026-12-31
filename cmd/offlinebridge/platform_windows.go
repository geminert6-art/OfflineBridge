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
		sid, e := currentSID()
		if e != nil {
			return e
		}
		// Protected, inheritable ACL: current user and SYSTEM only. We never
		// rewrite an existing folder's access policy.
		sddl := "O:" + sid.String() + "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + sid.String() + ")"
		descriptor, e := windows.SecurityDescriptorFromString(sddl)
		if e != nil {
			return e
		}
		sa := &windows.SecurityAttributes{SecurityDescriptor: descriptor}
		sa.Length = uint32(unsafe.Sizeof(*sa))
		p, e := windows.UTF16PtrFromString(dir)
		if e != nil {
			return e
		}
		if e = windows.CreateDirectory(p, sa); e != nil && !errors.Is(e, windows.ERROR_ALREADY_EXISTS) {
			return e
		}
		runtime.KeepAlive(descriptor)
	} else if e != nil {
		return e
	}
	return realDir(dir)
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
func checkPrivateRecord(path string, _ os.FileInfo) error { return privateACL(path) }
func checkReadyParent(path string, _ os.FileInfo) error   { return privateACL(path) }
func protectRecord(b []byte) ([]byte, error)              { return dpapiRecord(b, false) }
func unprotectRecord(b []byte) ([]byte, error)            { return dpapiRecord(b, true) }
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
