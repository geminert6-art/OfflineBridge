#import "EngineBridge.h"
@import Mobile;
#import <arpa/inet.h>
#import <dirent.h>
#import <errno.h>
#import <fcntl.h>
#import <ifaddrs.h>
#import <net/if.h>
#import <string.h>
#import <sys/stat.h>
#import <unistd.h>

@interface OBProtectorAdapter : NSObject <MobileSecretProtector>
@property(copy) OBTransform seal;
@property(copy) OBTransform unseal;
@end
@implementation OBProtectorAdapter
- (NSData *)protect:(NSData *)input error:(NSError **)out {
    NSData *v = input ? self.seal(input) : nil;
    if (!v && out) *out = [NSError errorWithDomain:@"org.offlinebridge.protection" code:1 userInfo:nil];
    return v;
}
- (NSData *)unprotect:(NSData *)input error:(NSError **)out {
    NSData *v = input ? self.unseal(input) : nil;
    if (!v && out) *out = [NSError errorWithDomain:@"org.offlinebridge.protection" code:2 userInfo:nil];
    return v;
}
@end
// Engine lifecycle and this holder are accessed only on the engine queue.
static OBProtectorAdapter *keyOwner;
BOOL OBInstallProtector(OBTransform seal, OBTransform unseal) {
    if (keyOwner) return YES;
    OBProtectorAdapter *p = [OBProtectorAdapter new]; p.seal=seal; p.unseal=unseal;
    NSError *e=nil;
    if (!MobileSetSecretProtector(p,&e) || e) return NO;
    keyOwner=p; return YES;
}
NSString *OBStartEngine(NSString *dir, NSString *label) {
    NSError *e=nil; NSString *v=MobileStart(dir,label,&e);
    return !e && v.length ? v : nil;
}
BOOL OBStopEngine(void) { NSError *e=nil; return MobileStop(&e) && !e; }
void OBCancelExports(void) { MobileCancelExportCopies(); }
void OBRefreshAddresses(void) {
    struct ifaddrs *list=NULL;
    if (getifaddrs(&list) != 0) return;
    NSMutableOrderedSet<NSString *> *ipv4=[NSMutableOrderedSet orderedSet];
    for (struct ifaddrs *p=list; p && ipv4.count<8; p=p->ifa_next) {
        if (!p->ifa_addr || p->ifa_addr->sa_family!=AF_INET || !p->ifa_name ||
            !(p->ifa_flags & IFF_UP) || (p->ifa_flags & IFF_LOOPBACK)) continue;
        // LAN Wi-Fi/Ethernet and Apple-created local bridges, never cellular,
        // VPN or AWDL. The core independently checks each advertised address.
        if (strncmp(p->ifa_name,"en",2)!=0 && strncmp(p->ifa_name,"bridge",6)!=0) continue;
        char buf[INET_ADDRSTRLEN];
        struct sockaddr_in *v=(struct sockaddr_in *)p->ifa_addr;
        if (inet_ntop(AF_INET,&v->sin_addr,buf,sizeof buf))
            [ipv4 addObject:[NSString stringWithUTF8String:buf]];
    }
    freeifaddrs(list);
    NSError *e=nil; (void)MobileSetNativeAddresses([ipv4.array componentsJoinedByString:@","],&e);
}
BOOL OBLockWorkspace(void) { NSError *e=nil; return MobileBeginMirrorOperation(&e) && !e; }
void OBUnlockWorkspace(void) { MobileEndMirrorOperation(); }
BOOL OBPublishWorkspaceFile(NSString *stage, NSString *leaf) {
    NSError *e=nil; return MobilePublishPrivateFile(stage,@"mirror",leaf,&e) && !e;
}
NSString *OBCopyExport(NSString *kind, NSString *relative) {
    NSError *e=nil; NSString *p=MobileCopyForExport(kind,relative,&e); return !e && p.length ? p:nil;
}
BOOL OBReleaseExport(NSString *path) { NSError *e=nil; return MobileReleaseExport(path,&e) && !e; }

int OBOpenDirectoryAt(int parent, const char *leaf) {
    return openat(parent,leaf,O_RDONLY|O_DIRECTORY|O_CLOEXEC|O_NOFOLLOW);
}
int OBCreateStageAt(int parent, const char *leaf) {
    return openat(parent,leaf,O_CREAT|O_EXCL|O_WRONLY|O_NOFOLLOW|O_CLOEXEC,(mode_t)0600);
}

static BOOL safePiece(NSString *s) {
    if (!s || s.length==0 || [s isEqual:@"."] || [s isEqual:@".."] || [s lengthOfBytesUsingEncoding:NSUTF8StringEncoding]>240) return NO;
    NSString *lower=s.lowercaseString;
    if ([lower isEqual:@".offlinebridge"] || [lower hasPrefix:@".offlinebridge-"] || [lower hasPrefix:@".offlinebridge."]) return NO;
    return [s rangeOfString:@"/"].location==NSNotFound && [s rangeOfString:@"\\"].location==NSNotFound &&
           [s rangeOfCharacterFromSet:NSCharacterSet.controlCharacterSet].location==NSNotFound;
}
// Names only. Open one held directory at a time and never follow aliases. A
// selected file is reopened and copied independently by the Go export gate.
NSArray<NSDictionary<NSString *,id> *> *OBListEntries(NSString *statePath, NSString *kind, NSArray<NSString *> *components) {
    NSString *folder=[kind isEqual:@"inbox"] ? @"Inbox" : [kind isEqual:@"mirror"] ? @"AppleSync" : nil;
    if (!folder || components.count>64) return nil;
    const int flags=O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC;
    int root=open(statePath.fileSystemRepresentation,flags);
    if (root<0) return nil;
    int fd=openat(root,folder.fileSystemRepresentation,flags); close(root);
    if (fd<0) return nil;
    for (NSString *s in components) {
        if (!safePiece(s)) { close(fd); return nil; }
        int child=openat(fd,s.fileSystemRepresentation,flags); close(fd);
        if (child<0) return nil;
        fd=child;
    }
    DIR *d=fdopendir(fd);
    if (!d) { close(fd); return nil; }
    NSMutableArray *items=[NSMutableArray array];
    int failure=0; NSUInteger scanned=0;
    for (;;) {
        errno=0; struct dirent *ent=readdir(d);
        if (!ent) { failure=errno; break; }
        if (++scanned>25000) { failure=EOVERFLOW; break; }
        NSString *s=[[NSFileManager defaultManager] stringWithFileSystemRepresentation:ent->d_name length:ent->d_namlen];
        if (!safePiece(s)) continue;
        struct stat st;
        if (fstatat(dirfd(d),ent->d_name,&st,AT_SYMLINK_NOFOLLOW)<0) continue;
        if (!S_ISDIR(st.st_mode) && !(S_ISREG(st.st_mode) && st.st_nlink==1)) continue;
        [items addObject:@{@"name":s,@"dir":@(S_ISDIR(st.st_mode)),@"size":@(MAX((off_t)0,st.st_size))}];
    }
    closedir(d);
    return failure ? nil : items;
}
