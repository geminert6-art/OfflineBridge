#import <Foundation/Foundation.h>
NS_ASSUME_NONNULL_BEGIN
// The Go Objective-C generator changes NSError conventions when imported into
// Swift. Keep all Go ABI details here. No JS/URL-driven native path dispatch.
typedef NSData * _Nullable (^OBTransform)(NSData *);
BOOL OBInstallProtector(OBTransform seal, OBTransform unseal);
NSString * _Nullable OBStartEngine(NSString *privateDirectory, NSString *label);
BOOL OBStopEngine(void);
void OBCancelExports(void);
void OBRefreshAddresses(void);
// POSIX openat(2) is variadic on Darwin. Export fixed-arity wrappers so
// the Swift overlay version cannot change which flags/mode are used.
int OBOpenDirectoryAt(int parent, const char *leaf);
int OBCreateStageAt(int parent, const char *leaf);
BOOL OBLockWorkspace(void);
void OBUnlockWorkspace(void);
BOOL OBPublishWorkspaceFile(NSString *stageName, NSString *leaf);
NSString * _Nullable OBCopyExport(NSString *kind, NSString *relative);
BOOL OBReleaseExport(NSString *absolutePath);
NSArray<NSDictionary<NSString *, id> *> * _Nullable OBListEntries(NSString *statePath, NSString *kind, NSArray<NSString *> *components);
NS_ASSUME_NONNULL_END
