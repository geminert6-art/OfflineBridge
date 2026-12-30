package org.offlinebridge.app;

import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.UriPermission;
import android.database.Cursor;
import android.net.Uri;
import android.provider.DocumentsContract;
import android.webkit.MimeTypeMap;

import org.json.JSONException;
import org.json.JSONObject;
import java.io.*;
import java.nio.file.*;
import java.util.*;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * Android Storage Access Framework boundary.
 * Only the system local DocumentsProvider is accepted for folder operations.
 * All writes are newly-created documents, verified after reading back. The
 * implementation never overwrites or deletes a pre-existing user document.
 */
final class SafWorkspace {
    static final int READ = Intent.FLAG_GRANT_READ_URI_PERMISSION;
    static final int WRITE = Intent.FLAG_GRANT_WRITE_URI_PERMISSION;
    private static final String LOCAL_AUTHORITY = "com.android.externalstorage.documents";
    private static final String BINDING = "selected_sync_tree";
    private static final String[] COLUMNS={
        DocumentsContract.Document.COLUMN_DOCUMENT_ID,
        DocumentsContract.Document.COLUMN_DISPLAY_NAME,
        DocumentsContract.Document.COLUMN_MIME_TYPE,
        DocumentsContract.Document.COLUMN_SIZE,
        DocumentsContract.Document.COLUMN_FLAGS
    };
    interface Progress { void update(String phase, int done, int total); }
    static final class Results {
        int copied, skipped, conflicts, failed, total, updated, mirrorNewer, generatedSkipped;
        long bytes;
        final List<String> problems=new ArrayList<>();
        void problem(String label) {
            failed++;
            if (problems.size()<6) problems.add(label);
        }
        String summary() {
            String s=copied+" copied · "+skipped+" already current";
            if (updated>0) s += " · "+updated+" private mirror updates (previous bytes retained)";
            if (mirrorNewer>0) s += " · "+mirrorNewer+" newer mirror files kept";
            if (generatedSkipped>0) s += " · "+generatedSkipped+" exported versions already tracked";
            if (conflicts>0) s += " · "+conflicts+" separate conflict/version copies";
            if (failed>0) s += " · "+failed+" not copied";
            if (!problems.isEmpty()) s += "\n"+String.join("\n",problems);
            return s;
        }
    }
    private static final class Doc {
        final Uri uri;
        final String id,name,mime;
        final long size;
        final int flags;
        final String relative;
        Doc(Uri uri,String id,String name,String mime,long size,int flags,String relative) {
            this.uri=uri;this.id=id;this.name=name;this.mime=mime;this.size=size;this.flags=flags;this.relative=relative;
        }
        boolean directory() { return DocumentsContract.Document.MIME_TYPE_DIR.equals(mime); }
        boolean virtual() { return (flags & DocumentsContract.Document.FLAG_VIRTUAL_DOCUMENT)!=0; }
    }
    final Context context;
    final ContentResolver resolver;
    final Path inbox, mirror, staging, history, ledgerPath;
    final SharedPreferences prefs;

    SafWorkspace(Context owner, Path state) {
        context=owner.getApplicationContext();
        resolver=context.getContentResolver();
        inbox=state.resolve("Inbox");
        mirror=state.resolve("AndroidSync");
        staging=state.resolve("AndroidSafStaging");
        history=state.resolve("AndroidMirrorHistory");
        ledgerPath=state.resolve("AndroidMirrorLedger.v1");
        prefs=context.getSharedPreferences("offlinebridge_saf_v1",Context.MODE_PRIVATE);
    }

    static Uri checkedTree(Uri uri) throws IOException {
        if (uri==null || !"content".equals(uri.getScheme()) || !LOCAL_AUTHORITY.equals(uri.getAuthority())
                || !DocumentsContract.isTreeUri(uri)) {
            throw new IOException("Choose a local folder from this device or an SD/USB drive, not a cloud provider.");
        }
        try {
            String id=DocumentsContract.getTreeDocumentId(uri);
            if (id==null || id.isEmpty() || id.length()>4096) throw new IOException("This folder is unavailable.");
            return DocumentsContract.buildTreeDocumentUri(LOCAL_AUTHORITY,id);
        } catch (IllegalArgumentException e) { throw new IOException("Invalid folder selection."); }
    }

    private Uri boundTree() {
        String raw=prefs.getString(BINDING,null);
        if (raw==null) return null;
        try { return checkedTree(Uri.parse(raw)); } catch (IOException e) { return null; }
    }

    private int grantFlags(Uri tree) {
        if (tree==null) return 0;
        int flags=0;
        for (UriPermission p: resolver.getPersistedUriPermissions()) {
            if (tree.equals(p.getUri())) {
                if(p.isReadPermission())flags|=READ;
                if(p.isWritePermission())flags|=WRITE;
            }
        }
        return flags;
    }
    boolean hasGrant(Uri tree) { return grantFlags(tree)==(READ|WRITE); }

    void bind(Uri supplied,int flags) throws Exception {
        Uri tree=checkedTree(supplied);
        Uri previous=boundTree();
        // Fixed root avoids mixing two unrelated external folders into a
        // previously peer-authorized mirror. Forgetting a permission does not
        // silently retarget that mirror.
        if (previous!=null && !previous.equals(tree))
            throw new IOException("This mirror belongs to another folder. Re-select the original folder; its private copies and sync relationships are retained.");
        if ((flags & (READ|WRITE))!=(READ|WRITE))
            throw new IOException("The selected folder did not grant read and write access.");
        int before=grantFlags(tree);
        resolver.takePersistableUriPermission(tree,READ|WRITE);
        int after=grantFlags(tree),newFlags=after&~before;
        if (after!=(READ|WRITE)) {
            if(newFlags!=0)try{resolver.releasePersistableUriPermission(tree,newFlags);}catch(Exception ignored){}
            throw new IOException("The system did not retain folder permission.");
        }
        if (!prefs.edit().putString(BINDING,tree.toString()).commit()) {
            if(newFlags!=0)try{resolver.releasePersistableUriPermission(tree,newFlags);}catch(Exception ignored){}
            throw new IOException("Could not save the selected folder.");
        }
    }

    void forget() throws Exception {
        Uri tree=boundTree();
        int flags=grantFlags(tree);
        if (tree!=null && flags!=0) resolver.releasePersistableUriPermission(tree,flags);
        // Preserve the association marker and all mirror files. This only
        // revokes storage access; the user manages LAN profiles separately.
    }

    JSONObject status() {
        JSONObject result=new JSONObject();
        Uri tree=boundTree();
        try {
            result.put("linked",tree!=null);
            result.put("granted",hasGrant(tree));
            result.put("mode","manual-mirror");
            result.put("historyAvailable",Files.isDirectory(history,LinkOption.NOFOLLOW_LINKS));
            result.put("label",tree!=null?"Selected local folder":"No folder selected");
            result.put("note","Import refreshes private copies and retains previous versions; save writes verified new versions to the selected folder.");
        } catch (JSONException ignored) {}
        return result;
    }

    private Uri requireBound() throws IOException {
        Uri tree=boundTree();
        if (!hasGrant(tree)) throw new IOException("Select or re-authorize the original local sync folder first.");
        return tree;
    }

    private Uri doc(Uri tree,String id) { return DocumentsContract.buildDocumentUriUsingTree(tree,id); }
    private String rootID(Uri tree) { return DocumentsContract.getTreeDocumentId(tree); }
    private List<Doc> children(Uri tree,String parent,String prefix,AtomicBoolean cancel) throws IOException {
        List<Doc> items=new ArrayList<>();
        Set<String> ids=new HashSet<>();
        Uri uri=DocumentsContract.buildChildDocumentsUriUsingTree(tree,parent);
        try (Cursor cursor=resolver.query(uri,COLUMNS,null,null,null)) {
            if (cursor==null) throw new IOException("The selected folder is not readable.");
            while (cursor.moveToNext()) {
                SafeFiles.checkCancel(cancel);
                if (items.size()>=SafeFiles.MAX_ENTRIES) throw new IOException("Folder contains too many entries.");
                String id=cursor.getString(0),name=cursor.getString(1),mime=cursor.getString(2);
                if (id==null || id.length()>4096 || name==null || mime==null || !ids.add(id))
                    throw new IOException("The storage provider returned invalid folder entries.");
                long size=cursor.isNull(3)?-1:cursor.getLong(3);
                int flags=cursor.isNull(4)?0:cursor.getInt(4);
                String relative=prefix.isEmpty()?name:prefix+"/"+name;
                items.add(new Doc(doc(tree,id),id,name,mime,size,flags,relative));
            }
        } catch (SecurityException e) {
            throw new IOException("Folder access was revoked; select the original folder again.");
        } catch (IllegalArgumentException e) {
            throw new IOException("The selected folder is no longer available.");
        }
        return items;
    }

    private List<Doc> scan(Uri tree,AtomicBoolean cancel) throws IOException {
        List<Doc> docs=new ArrayList<>();
        Set<String> visited=new HashSet<>();
        Set<String> paths=new HashSet<>();
        Deque<Doc> dirs=new ArrayDeque<>();
        String root=rootID(tree);
        visited.add(root);
        dirs.add(new Doc(doc(tree,root),root,"",DocumentsContract.Document.MIME_TYPE_DIR,-1,0,""));
        int entries=0;
        long sum=0;
        while (!dirs.isEmpty()) {
            Doc parent=dirs.remove();
            for (Doc item:children(tree,parent.id,parent.relative,cancel)) {
                if (++entries>SafeFiles.MAX_ENTRIES) throw new IOException("Folder contains too many entries.");
                if (SafeFiles.internal(item.name)) continue;
                SafeFiles.checkedRelative(item.relative);
                if (!visited.add(item.id) || !paths.add(SafeFiles.fold(item.relative)))
                    throw new IOException("Folder contains duplicate or case-equivalent paths.");
                if (item.directory()) { dirs.add(item); continue; }
                if (item.virtual()) throw new IOException("Virtual files are not supported in offline mirror folders.");
                if (docs.size()>=SafeFiles.MAX_FILES || item.size>SafeFiles.MAX_FILE_SIZE)
                    throw new IOException("Folder exceeds supported transfer limits.");
                if (item.size>=0) {
                    if (sum>SafeFiles.MAX_TREE_BYTES-item.size) throw new IOException("Folder exceeds supported transfer limits.");
                    sum+=item.size;
                }
                docs.add(item);
            }
        }
        docs.sort(Comparator.comparing(d->d.relative));
        return docs;
    }

    private InputStream open(Doc item) throws IOException {
        InputStream in=resolver.openInputStream(item.uri);
        if (in==null) throw new IOException("An item could not be opened.");
        return in;
    }
    private SafeFiles.Digest hash(Doc item,AtomicBoolean cancel) throws IOException {
        if (item.directory() || item.virtual()) throw new IOException("Unsupported storage item.");
        try (InputStream in=open(item)) { return SafeFiles.copy(in,null,item.size,cancel); }
    }

    private Path findChild(Path parent,String wanted) throws IOException {
        Path found=null;
        if (!Files.isDirectory(parent,LinkOption.NOFOLLOW_LINKS) || Files.isSymbolicLink(parent))
            throw new IOException("Private mirror folder is unavailable.");
        try (DirectoryStream<Path> children=Files.newDirectoryStream(parent)) {
            int entries=0;
            for (Path child:children) {
                if(++entries>SafeFiles.MAX_ENTRIES)throw new IOException("Private mirror folder exceeds entry limits.");
                if (SafeFiles.fold(child.getFileName().toString()).equals(SafeFiles.fold(wanted))) {
                    if (found!=null) throw new IOException("Private mirror has case-equivalent entries.");
                    found=child;
                }
            }
        }
        return found;
    }

    private Path mirrorParent(String relative) throws IOException {
        String[] parts=SafeFiles.checkedRelative(relative).split("/");
        Path parent=mirror;
        for (int i=0;i<parts.length-1;i++) {
            Path item=findChild(parent,parts[i]);
            if (item==null) {
                Path created=parent.resolve(parts[i]);
                try { Files.createDirectory(created); } catch (FileAlreadyExistsException ignored) {}
                item=findChild(parent,parts[i]);
            }
            if (item==null || !item.getFileName().toString().equals(parts[i])
                    || !Files.isDirectory(item,LinkOption.NOFOLLOW_LINKS) || Files.isSymbolicLink(item))
                throw new IOException("A mirror folder name conflicts with an existing item.");
            parent=item;
        }
        return parent;
    }

    private static void syncDirectory(Path directory)throws IOException {
        java.io.FileDescriptor fd=null;
        try{
            if(!Files.isDirectory(directory,LinkOption.NOFOLLOW_LINKS)||Files.isSymbolicLink(directory))
                throw new IOException("Private mirror directory is unavailable.");
            fd=android.system.Os.open(directory.toString(),android.system.OsConstants.O_RDONLY|
                    android.system.OsConstants.O_CLOEXEC,0);
            android.system.Os.fsync(fd);
        }catch(android.system.ErrnoException e){throw new IOException("Could not make private mirror changes durable.",e);}
        finally{if(fd!=null)try{android.system.Os.close(fd);}catch(android.system.ErrnoException ignored){}}
    }
    private MirrorLedger ledger(Uri tree)throws IOException {
        return MirrorLedger.open(ledgerPath,MirrorLedger.key(tree.toString()));
    }
    private static String docKey(Doc item){return MirrorLedger.key(item.id);}
    private void publishPrivate(Path temp,String kind,String relative)throws IOException{
        try{mobile.Mobile.publishPrivateFile(temp.getFileName().toString(),kind,relative);}
        catch(Exception e){throw new IOException("Atomic private publication failed; no existing file was intentionally replaced.",e);}
    }
    private void publishNewDurable(Path temp,Path target)throws IOException{
        publishPrivate(temp,"mirror",mirror.toAbsolutePath().normalize().relativize(target.toAbsolutePath().normalize()).toString().replace(java.io.File.separatorChar,'/'));
        Path stop=mirror.toAbsolutePath().normalize().getParent();
        for(Path dir=target.getParent();dir!=null;dir=dir.getParent()){
            syncDirectory(dir);if(dir.equals(stop))break;
        }
        syncDirectory(temp.getParent());
    }

    /** Refreshes selected local folder into the private peer-sync mirror.
     * Only a one-sided edit with an exact common baseline may replace a
     * private mirror filename, and only after retaining the previous inode.
     * Provider originals are read-only during this action. */
    Results importMirror(Progress progress,AtomicBoolean cancel) throws Exception {
        Uri tree=requireBound();
        MirrorLedger ledger=ledger(tree); // corrupt metadata cannot authorize replacement
        Files.createDirectories(staging);
        if (Files.isSymbolicLink(staging)) throw new IOException("Private staging is unavailable.");
        progress.update("Checking local folder",0,0);
        List<Doc> list=scan(tree,cancel);
        MirrorFiles.HistoryBudget budget=new MirrorFiles.HistoryBudget(history,cancel);
        Results result=new Results();
        result.total=list.size();
        int done=0, dirtySteps=0;
        try{
            for (Doc item:list) {
                SafeFiles.checkCancel(cancel);
                if (!hasGrant(tree)) throw new IOException("Folder access was revoked.");
                progress.update("Importing "+item.name,done,list.size());
                Path temp=null;
                try {
                    Path parent=mirrorParent(item.relative);
                    Path original=findChild(parent,item.name);
                    // Stage the complete SAF stream before exposing it to the
                    // peer-sync engine. Unknown provider sizes remain bounded.
                    long usable=staging.toFile().getUsableSpace();
                    final long capacity=Math.max(0,usable-(32L<<20));
                    if (capacity==0 || item.size>=0 && capacity<item.size) throw new IOException("Not enough private storage.");
                    temp=Files.createTempFile(staging,".offlinebridge-import-", ".part");
                    SafeFiles.Digest digest;
                    try (InputStream in=open(item);
                         FileOutputStream out=new FileOutputStream(temp.toFile(),false)) {
                        OutputStream bounded=new OutputStream(){
                            long count;
                            private void fit(int n)throws IOException{if(count>capacity-n)throw new IOException("Not enough private storage.");count+=n;}
                            @Override public void write(int b)throws IOException{fit(1);out.write(b);}
                            @Override public void write(byte[] b,int off,int n)throws IOException{fit(n);out.write(b,off,n);}
                            @Override public void flush()throws IOException{out.flush();}
                        };
                        digest=SafeFiles.copy(in,bounded,item.size,cancel);
                        out.getFD().sync();
                    }
                    boolean regular=original!=null&&Files.isRegularFile(original,LinkOption.NOFOLLOW_LINKS)&&!Files.isSymbolicLink(original);
                    boolean exact=original==null||original.getFileName().toString().equals(item.name);
                    SafeFiles.Digest prior=regular?SafeFiles.hash(original,cancel):null;
                    if(ledger.generatedUnchanged(docKey(item),digest)){
                        // A user may have renamed a generated saved version
                        // back to the canonical path. Once both agree on that
                        // exact path, it is common content rather than an echo.
                        if(exact&&digest.same(prior)){
                            ledger.clearGenerated(docKey(item));ledger.common(item.relative,digest);
                        }else result.generatedSkipped++;
                        result.skipped++;
                        continue;
                    }
                    MirrorLedger.Change change=MirrorLedger.decide(ledger.baseline(item.relative),digest,prior,exact,original!=null&&!regular);
                    if(change==MirrorLedger.Change.SAME){
                        ledger.common(item.relative,digest);result.skipped++;continue;
                    }
                    if(change==MirrorLedger.Change.CASE_MATCH){result.skipped++;continue;}
                    if(change==MirrorLedger.Change.MIRROR_EDIT){
                        // External source still matches common content; do not
                        // resurrect an obsolete version over a peer-side edit.
                        result.skipped++;result.mirrorNewer++;continue;
                    }
                    if (result.bytes>SafeFiles.MAX_TREE_BYTES-digest.size)
                        throw new IOException("Folder exceeds supported transfer limits.");
                    if(change==MirrorLedger.Change.ANDROID_EDIT){
                        try{
                            MirrorFiles.replaceRetaining(mirror,history,temp,original,item.relative,prior,digest,cancel,SafWorkspace::syncDirectory,budget,this::publishPrivate);
                            temp=null;
                            result.copied++;result.updated++;result.bytes+=digest.size;
                            ledger.common(item.relative,digest);
                            continue;
                        }catch(InterruptedIOException e){throw e;}
                         catch(IOException e){
                            // If cancellation/durability failed after the move,
                            // staged bytes may already be canonical. Never
                            // attempt a second destructive operation. Otherwise
                            // safely fall back to a separate conflict copy.
                            if(temp==null||!Files.exists(temp,LinkOption.NOFOLLOW_LINKS))throw e;
                            if(!SafeFiles.hash(original,cancel).same(prior))throw e;
                            change=MirrorLedger.Change.CONFLICT;
                        }
                    }
                    boolean conflict=change==MirrorLedger.Change.CONFLICT;
                    Path target=parent.resolve(item.name);
                    if(conflict){
                        target=null;boolean existingVersion=false;
                        for(int i=1;i<=1000;i++){
                            String candidateRel=SafeFiles.conflictRelative(item.relative,"Android",digest.sha256,i);
                            String candidate=candidateRel.substring(candidateRel.lastIndexOf('/')+1);
                            Path existing=findChild(parent,candidate);
                            if(existing==null){target=parent.resolve(candidate);break;}
                            if(Files.isRegularFile(existing,LinkOption.NOFOLLOW_LINKS)&&SafeFiles.hash(existing,cancel).same(digest)){
                                existingVersion=true;break;
                            }
                        }
                        if(target==null){
                            if(!existingVersion)throw new IOException("Too many conflicting mirror names.");
                            result.skipped++;continue;
                        }
                    }
                    publishNewDurable(temp,target);
                    temp=null;
                    if(!SafeFiles.hash(target,null).same(digest))throw new IOException("Published mirror copy could not be verified.");
                    result.copied++;result.bytes+=digest.size;
                    if(conflict)result.conflicts++;
                    else ledger.common(item.relative,digest);
                }catch(InterruptedIOException e){throw e;}
                 catch(Exception e){result.problem("Could not import: "+safeLabel(item.name));}
                finally{
                    if(temp!=null)try{Files.deleteIfExists(temp);}catch(IOException ignored){}
                    done++;dirtySteps++;
                    if(dirtySteps>=64){ledger.save(SafWorkspace::syncDirectory);dirtySteps=0;}
                }
            }
        }finally{
            // Earlier successful copies always remain recoverable; atomically
            // save their common/hash receipts, including on cancellation.
            ledger.save(SafWorkspace::syncDirectory);
        }
        progress.update("Import finished",done,list.size());
        return result;
    }

    private static String safeLabel(String label) {
        if (label==null) return "item";
        StringBuilder out=new StringBuilder();
        label.codePoints().limit(90).forEach(cp-> {
            if (!Character.isISOControl(cp) && Character.getType(cp)!=Character.FORMAT) out.appendCodePoint(cp);
        });
        return out.toString();
    }

    private Doc named(List<Doc> children,String name) throws IOException {
        Doc result=null;
        String folded=SafeFiles.fold(name);
        for (Doc item:children) {
            if (SafeFiles.fold(item.name).equals(folded)) {
                if (result!=null) throw new IOException("Destination has ambiguous file names.");
                result=item;
            }
        }
        return result;
    }

    private Doc create(Uri tree,String parent,String mime,String name,List<Doc> before,AtomicBoolean cancel) throws Exception {
        SafeFiles.checkedComponent(name);
        SafeFiles.checkCancel(cancel);
        Uri uri=DocumentsContract.createDocument(resolver,doc(tree,parent),mime,name);
        if (uri==null || !LOCAL_AUTHORITY.equals(uri.getAuthority()) || !DocumentsContract.isDocumentUri(context,uri))
            throw new IOException("Destination did not create the requested item.");
        String id=DocumentsContract.getDocumentId(uri);
        // Never write or delete if a provider reports an old document ID.
        for (Doc old:before) if (old.id.equals(id)) throw new IOException("Destination did not create a new item.");
        List<Doc> after=children(tree,parent,"",cancel);
        for (Doc created:after) {
            if (created.id.equals(id)) return created;
        }
        throw new IOException("New item could not be verified inside the selected folder.");
    }

    private Doc ensureDirectory(Uri tree,String parent,String name,AtomicBoolean cancel) throws Exception {
        SafeFiles.checkedComponent(name);
        List<Doc> list=children(tree,parent,"",cancel);
        Doc found=named(list,name);
        if (found!=null && found.directory() && name.equals(found.name)) return found;
        if (found==null) {
            Doc created=create(tree,parent,DocumentsContract.Document.MIME_TYPE_DIR,name,list,cancel);
            if (!created.directory()) throw new IOException("Destination returned a non-folder item.");
            return created;
        }
        // A file or case variant occupies the desired folder path.
        String hash=SafeFiles.hex(java.security.MessageDigest.getInstance("SHA-256")
                .digest(name.getBytes(java.nio.charset.StandardCharsets.UTF_8)));
        for (int i=1;i<=1000;i++) {
            String alternate=SafeFiles.conflictName(name,"OfflineBridge folder",hash,i);
            Doc old=named(list,alternate);
            if (old!=null && old.directory() && old.name.equals(alternate)) return old;
            if (old==null) {
                Doc created=create(tree,parent,DocumentsContract.Document.MIME_TYPE_DIR,alternate,list,cancel);
                if (created.directory()) return created;
                throw new IOException("Destination returned a non-folder item.");
            }
        }
        throw new IOException("Too many conflicting destination folders.");
    }

    private static String mime(String name) {
        int dot=name.lastIndexOf('.');
        String ext=dot>=0?name.substring(dot+1).toLowerCase(Locale.ROOT):"";
        String mime=MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext);
        return mime==null?"application/octet-stream":mime;
    }

    private String receiptKey(Uri tree,String parent,String relative,SafeFiles.Digest digest) throws Exception {
        byte[] input=(tree.toString()+"\0"+parent+"\0"+relative+"\0"+digest.sha256)
                .getBytes(java.nio.charset.StandardCharsets.UTF_8);
        return "receipt_"+SafeFiles.hex(java.security.MessageDigest.getInstance("SHA-256").digest(input));
    }

    Results exportInbox(Uri supplied,Progress progress,AtomicBoolean cancel) throws Exception {
        // Inbox is not one sync tree: separate approved offers can have
        // case-equivalent paths and exceed the index's cumulative file limit.
        Uri tree=checkedTree(supplied);
        Results result=new Results();
        List<SafeFiles.Entry> batch=new ArrayList<>(256);
        progress.update("Checking private Inbox",0,0);
        try{
            SafeFiles.visitInbox(inbox,cancel,item->{
                batch.add(item);
                if(batch.size()==256)exportInboxBatch(tree,batch,result,progress,cancel);
            });
            if(!batch.isEmpty())exportInboxBatch(tree,batch,result,progress,cancel);
        }catch(InterruptedIOException e){throw e;}
        catch(IOException e){
            throw new IOException("Inbox saving stopped. Completed copies remain verified; no existing files were replaced. Review the selected destination before retrying.",e);
        }
        progress.update("Inbox save finished",result.total,result.total);
        return result;
    }

    private void exportInboxBatch(Uri tree,List<SafeFiles.Entry> batch,Results total,Progress progress,AtomicBoolean cancel)throws IOException{
        Results next;
        try{
            int previous=total.total;
            next=exportEntries(tree,batch,(phase,done,count)->progress.update(phase+" · "+(previous+done)+" checked",0,0),cancel,null);
        }catch(InterruptedIOException e){throw e;}
        catch(Exception e){throw new IOException("Inbox save did not finish; earlier copies remain",e);}
        total.copied+=next.copied;total.skipped+=next.skipped;total.conflicts+=next.conflicts;
        total.failed+=next.failed;total.total+=next.total;total.bytes+=next.bytes;
        for(String problem:next.problems)if(total.problems.size()<6)total.problems.add(problem);
        batch.clear();
    }
    Results exportMirror(Progress progress,AtomicBoolean cancel) throws Exception {
        Uri tree=requireBound();
        MirrorLedger ledger=null;
        try{ledger=ledger(tree);}catch(IOException ignored){}
        // Even an unreadable baseline must not block recovering the private
        // files: export is always no-overwrite, with verification.
        Results r=exportTree(tree,mirror,false,progress,cancel,ledger);
        if(ledger==null)r.problem("Mirror baseline could not be read; copies were saved safely without echo receipts.");
        return r;
    }
    Results exportMirrorHistory(Uri supplied,Progress progress,AtomicBoolean cancel)throws Exception{
        if(!Files.isDirectory(history,LinkOption.NOFOLLOW_LINKS))return new Results();
        return exportTree(checkedTree(supplied),history,false,progress,cancel,null);
    }
    private static final class FolderTarget{
        final String id;final boolean canonical;
        FolderTarget(String id,boolean canonical){this.id=id;this.canonical=canonical;}
    }

    private Results exportTree(Uri tree,Path source,boolean skipHidden,Progress progress,AtomicBoolean cancel,
                               MirrorLedger ledger) throws Exception {
        progress.update("Checking private files",0,0);
        List<SafeFiles.Entry> entries=SafeFiles.list(source,skipHidden,cancel);
        return exportEntries(tree,entries,progress,cancel,ledger);
    }

    private Results exportEntries(Uri tree,List<SafeFiles.Entry> entries,Progress progress,AtomicBoolean cancel,
                                  MirrorLedger ledger)throws Exception {
        Results result=new Results(); result.total=entries.size();
        int done=0;
        Map<String,FolderTarget> folders=new HashMap<>(); folders.put("",new FolderTarget(rootID(tree),true));
        int dirtySteps=0;
        try{
        for (SafeFiles.Entry item:entries) {
            SafeFiles.checkCancel(cancel);
            String[] parts=item.relative.split("/");
            String basename=parts[parts.length-1];
            progress.update("Saving "+basename,done,entries.size());
            Doc created=null;
            try {
                String parent=rootID(tree);
                String prefix="";boolean canonical=true;
                for (int i=0;i<parts.length-1;i++) {
                    prefix=prefix.isEmpty()?parts[i]:prefix+"/"+parts[i];
                    FolderTarget saved=folders.get(prefix);
                    if (saved==null) {
                        Doc folder=ensureDirectory(tree,parent,parts[i],cancel);
                        saved=new FolderTarget(folder.id,canonical&&parts[i].equals(folder.name));
                        folders.put(prefix,saved);
                    }
                    parent=saved.id;canonical=saved.canonical;
                }
                SafeFiles.Digest digest=SafeFiles.hash(item.path,cancel);
                List<Doc> list=children(tree,parent,"",cancel);
                String key=receiptKey(tree,parent,item.relative,digest);
                String previous=prefs.getString(key,null);
                if (previous!=null) {
                    boolean same=false;
                    for (Doc old:list) if (previous.equals(old.id) && !old.directory() && !old.virtual()
                            && (old.size<0 || old.size==digest.size)) {
                        if (hash(old,cancel).same(digest)) same=true;
                        break;
                    }
                    if (same) {
                        if(ledger!=null&&previous!=null)ledger.markGenerated(MirrorLedger.key(previous),digest);
                        result.skipped++; continue;
                    }
                }
                Doc old=named(list,basename);
                if (old!=null && !old.directory() && !old.virtual()
                        && (old.size<0 || old.size==digest.size) && hash(old,cancel).same(digest)) {
                    if(ledger!=null&&canonical&&basename.equals(old.name)){
                        ledger.common(item.relative,digest);ledger.clearGenerated(docKey(old));
                    }
                    result.skipped++; continue;
                }
                boolean conflict=old!=null;
                String outputName=basename;
                if (conflict) {
                    outputName=null;
                    boolean same=false;
                    for (int i=1;i<=1000;i++) {
                        String candidate=SafeFiles.conflictName(basename,"OfflineBridge",digest.sha256,i);
                        Doc found=named(list,candidate);
                        if (found==null) { outputName=candidate; break; }
                        if (!found.directory() && !found.virtual()
                                && (found.size<0 || found.size==digest.size)
                                && hash(found,cancel).same(digest)) { same=true; break; }
                    }
                    if (same) { result.skipped++; continue; }
                    if (outputName==null) throw new IOException("Too many conflicting destination names.");
                }
                created=create(tree,parent,mime(outputName),outputName,list,cancel);
                if (created.directory() || created.virtual()) throw new IOException("Destination returned a non-file document.");
                SafeFiles.Digest written;
                try (InputStream in=SafeFiles.openRegular(item.path);
                     OutputStream out=resolver.openOutputStream(created.uri,"wt")) {
                    if (out==null) throw new IOException("Destination is not writable.");
                    written=SafeFiles.copy(in,out,digest.size,cancel);
                }
                if (!written.same(digest)) throw new IOException("Source changed during export.");
                // Re-query metadata, since initial size was zero.
                Doc verified=null;
                for (Doc fresh:children(tree,parent,"",cancel)) if (fresh.id.equals(created.id)) {
                    verified=fresh; break;
                }
                if (verified==null) throw new IOException("Saved copy could not be located.");
                try (InputStream check=open(verified)) {
                    if (!SafeFiles.copy(check,null,-1,cancel).same(digest))
                        throw new IOException("Saved copy did not pass integrity verification.");
                }
                if (!outputName.equals(verified.name)) {
                    // Providers may choose a different display name. Bound
                    // this cache; common exact-name copies need no receipt.
                    if (prefs.getAll().size()>2048) {
                        SharedPreferences.Editor edit=prefs.edit();
                        for (String oldKey:prefs.getAll().keySet()) if (oldKey.startsWith("receipt_")) edit.remove(oldKey);
                        edit.apply();
                    }
                    prefs.edit().putString(key,verified.id).apply();
                }
                // Mark a successfully verified new document as our own echo
                // only when it differs from the canonical mirror path.
                // A later user edit to that document invalidates the receipt.
                Doc saved=verified;
                created=null; // successfully published; never remove on ledger failure
                result.copied++; result.bytes+=digest.size;
                if (conflict) result.conflicts++;
                if(ledger!=null)try{
                    if(conflict||!canonical||!basename.equals(saved.name))ledger.markGenerated(docKey(saved),digest);
                    else {ledger.common(item.relative,digest);ledger.clearGenerated(docKey(saved));}
                }catch(IOException metadata){
                    result.problem("Saved and verified: "+safeLabel(basename)+"; mirror receipt could not be recorded.");
                }
            } catch (InterruptedIOException e) {
                removeNew(created); throw e;
            } catch (Exception e) {
                boolean cleaned=removeNew(created);
                result.problem("Could not save: "+safeLabel(basename)+(cleaned?"":" (an incomplete new copy may remain)"));
            } finally {
                done++;dirtySteps++;
                if(ledger!=null&&dirtySteps>=64){ledger.save(SafWorkspace::syncDirectory);dirtySteps=0;}
            }
        }
        }finally{
            if(ledger!=null)ledger.save(SafWorkspace::syncDirectory);
        }
        progress.update("Save finished",done,entries.size());
        return result;
    }

    private boolean removeNew(Doc created) {
        // Never delete a provider document, including one just created by
        // this attempt: another application/user may have edited it after
        // creation. A failed new copy is reported and left for user review.
        return created==null;
    }
}
