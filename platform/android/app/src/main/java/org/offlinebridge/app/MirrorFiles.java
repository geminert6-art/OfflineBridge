package org.offlinebridge.app;

import java.io.IOException;
import java.io.InputStream;
import java.io.FileOutputStream;
import java.nio.file.*;
import java.util.concurrent.atomic.AtomicBoolean;

/** App-private, gated replacement only after a durable previous-version copy.
 * Android provider documents are never passed here. */
final class MirrorFiles {
    private static final int MAX_HISTORY_FILES=16384;
    static final class HistoryBudget {
        private int count;
        HistoryBudget(Path history,AtomicBoolean cancel)throws IOException{
            try{
                count=Files.exists(history,LinkOption.NOFOLLOW_LINKS)?SafeFiles.list(history,false,cancel).size():0;
            }catch(java.io.InterruptedIOException e){throw e;}
             catch(IOException e){count=MAX_HISTORY_FILES;}

        }
        void check()throws IOException{if(count>=MAX_HISTORY_FILES)throw new IOException("Private mirror history is full; preserve separate copies instead.");}
        void added(){count++;}
    }

    interface Publisher { void publish(Path stage,String kind,String relative)throws IOException; }

    static Path replaceRetaining(Path mirror,Path history,Path staged,Path original,
                                 String relative,SafeFiles.Digest oldVersion,SafeFiles.Digest newVersion,
                                 AtomicBoolean cancel,MirrorLedger.DirectorySync sync,HistoryBudget budget,Publisher publisher)throws IOException{
        SafeFiles.checkedRelative(relative);
        Path expected=SafeFiles.target(mirror,relative,false);
        if(!expected.equals(original.toAbsolutePath().normalize())||
                !SafeFiles.hash(original,cancel).same(oldVersion)||
                !SafeFiles.hash(staged,cancel).same(newVersion))
            throw new IOException("Private mirror changed; import again.");
        Files.createDirectories(history);
        if(Files.isSymbolicLink(history))throw new IOException("Private mirror history is unavailable.");
        // The version name contains both the original basename and its hash.
        // Parent path is preserved; no provider path or external root is used.
        Path backup=null;
        for(int n=1;n<=1000;n++){
            String filename=SafeFiles.conflictRelative(relative,"Previous",oldVersion.sha256,n);
            Path candidate=SafeFiles.target(history,filename,true);
            if(Files.exists(candidate,LinkOption.NOFOLLOW_LINKS)){
                if(Files.isRegularFile(candidate,LinkOption.NOFOLLOW_LINKS)&&SafeFiles.hash(candidate,cancel).same(oldVersion)){
                    backup=candidate;break;
                }
            }else{
                // Limit retained history metadata; never prune previous bytes
                // automatically. Falling back to a conflict copy is safe.
                budget.check();
                if(staged.getParent().toFile().getUsableSpace()<oldVersion.size+(32L<<20))
                    throw new IOException("Not enough space to retain the previous private mirror version.");
                Path savedStage=Files.createTempFile(staged.getParent(),".offlinebridge-history-",".part");
                try{
                    SafeFiles.Digest saved;
                    try(InputStream in=SafeFiles.openRegular(original);FileOutputStream out=new FileOutputStream(savedStage.toFile(),false)){
                        saved=SafeFiles.copy(in,out,oldVersion.size,cancel);
                        out.getFD().sync();
                    }
                    if(!saved.same(oldVersion)||!SafeFiles.hash(savedStage,cancel).same(oldVersion))
                        throw new IOException("Previous private mirror bytes changed while preserving them.");
                    // Android may deny hardlinks even in app-private storage.
                    // The production publisher uses held-root renameat2 with
                    // RENAME_NOREPLACE for atomic no-clobber publication.
                    publisher.publish(savedStage,"history",filename);
                    budget.added();backup=candidate;break;
                }finally{Files.deleteIfExists(savedStage);}
            }
        }
        if(backup==null||!SafeFiles.hash(backup,cancel).same(oldVersion))
            throw new IOException("Could not retain the previous mirror version.");
        // Make the verified backup pathname and every parent durable before
        // replacing the canonical private filename. Both incoming and
        // preserved previous bytes were fsynced while staged.
        Path stop=history.toAbsolutePath().normalize().getParent();
        for(Path dir=backup.getParent();dir!=null;dir=dir.getParent()){
            sync.sync(dir);if(dir.equals(stop))break;
        }
        SafeFiles.checkCancel(cancel);
        if(!SafeFiles.hash(original,cancel).same(oldVersion))
            throw new IOException("Private mirror changed; previous bytes retained.");
        Files.move(staged,original,StandardCopyOption.ATOMIC_MOVE,StandardCopyOption.REPLACE_EXISTING);
        sync.sync(original.getParent());
        if(!staged.getParent().equals(original.getParent()))sync.sync(staged.getParent());
        if(!SafeFiles.hash(original,null).same(newVersion))
            throw new IOException("Private mirror publication could not be verified; previous bytes retained.");
        return backup;
    }
}
