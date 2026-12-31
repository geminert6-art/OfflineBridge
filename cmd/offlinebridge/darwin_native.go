//go:build darwin && !ios && cgo

package main

/*
#include <sys/types.h>
#include <sys/acl.h>
#include <sys/param.h>
#include <sys/stat.h>
#include <fcntl.h>
#include <errno.h>
// Ask independently whether the metadata read succeeded and whether an ACL
// was present. A null acl_get_fd_np result alone conflates these conditions.
static int OBCheckACL(int fd) {
 filesec_t fs = filesec_init(); struct stat st; int present = 0;
 if (!fs) return -1;
 if (fstatx_np(fd, &st, fs) != 0 || filesec_query_property(fs, FILESEC_ACL, &present) != 0) {
   filesec_free(fs); return -1;
 }
 if (!present) { filesec_free(fs); return 0; }
 acl_t a = NULL;
 int r = filesec_get_property(fs, FILESEC_ACL, &a);
 filesec_free(fs);
 if (r != 0 || !a) return -1;
 if (acl_valid(a) != 0) { acl_free(a); return -1; }
 // Reject every allow ACE (including inherited ACEs), not harmless denies.
 acl_entry_t ent; int which=ACL_FIRST_ENTRY;
 for (;;) {
   errno=0;
   if (acl_get_entry(a,which,&ent)!=0) {
     int e=errno; acl_free(a);
     // Darwin's acl_get_entry uses -1/EINVAL at the end, not POSIX's 0.
     return e==EINVAL ? 0 : -1;
   }
   which=ACL_NEXT_ENTRY; acl_tag_t tag;
   if(acl_get_tag_type(ent,&tag)!=0 || tag!=ACL_EXTENDED_DENY){acl_free(a);return -1;}
 }
}
static int OBDescriptorPath(int fd,char out[MAXPATHLEN]) {return fcntl(fd,F_GETPATH,out);}
*/
import "C"
import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

func macNoExtendedGrants(f *os.File) error {
	r := C.OBCheckACL(C.int(f.Fd()))
	runtime.KeepAlive(f)
	if r != 0 {
		return errors.New("private state has extended access permissions; choose a fresh private folder")
	}
	return nil
}
func macDescriptorPath(f *os.File) (string, error) {
	var out [C.MAXPATHLEN]C.char
	r, e := C.OBDescriptorPath(C.int(f.Fd()), &out[0])
	runtime.KeepAlive(f)
	if r != 0 {
		return "", e
	}
	p := C.GoString(&out[0])
	if !filepath.IsAbs(p) {
		return "", errors.New("could not identify local directory")
	}
	return filepath.Clean(p), nil
}
