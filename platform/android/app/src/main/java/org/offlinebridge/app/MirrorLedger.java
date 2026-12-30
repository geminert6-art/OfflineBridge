package org.offlinebridge.app;

import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.security.MessageDigest;
import java.util.*;

/**
 * Durable, app-private three-way baseline for the selected Android folder and
 * its private peer-sync mirror. The provider's canonical documents are never
 * overwritten. A corrupt ledger cannot silently authorize replacement.
 */
final class MirrorLedger {
    private static final int MAGIC=0x4f424d4c; // OBML
    private static final int VERSION=1;
    private static final int MAX_GENERATED=SafeFiles.MAX_FILES*2;
    private static final long MAX_BYTES=32L<<20;

    enum Change { ADD, SAME, ANDROID_EDIT, MIRROR_EDIT, CONFLICT, CASE_MATCH }
    interface DirectorySync { void sync(Path directory)throws IOException; }

    final Path path;
    final String binding;
    final TreeMap<String,SafeFiles.Digest> common=new TreeMap<>();
    private final HashMap<String,String> foldedCommon=new HashMap<>();
    final TreeMap<String,SafeFiles.Digest> generated=new TreeMap<>();
    private boolean dirty;

    private MirrorLedger(Path path,String binding){this.path=path;this.binding=binding;}

    static String key(String value) {
        try{return SafeFiles.hex(MessageDigest.getInstance("SHA-256").digest(value.getBytes(StandardCharsets.UTF_8)));}
        catch(Exception e){throw new AssertionError(e);}
    }

    static Change decide(SafeFiles.Digest common, SafeFiles.Digest android, SafeFiles.Digest mirror,
                         boolean exactName, boolean blockedByNonFile) {
        if(blockedByNonFile)return Change.CONFLICT;
        if(mirror==null)return Change.ADD;
        if(android.same(mirror))return exactName?Change.SAME:Change.CASE_MATCH;
        if(!exactName || common==null)return Change.CONFLICT;
        if(common.same(mirror))return Change.ANDROID_EDIT;
        if(common.same(android))return Change.MIRROR_EDIT;
        return Change.CONFLICT;
    }

    static MirrorLedger open(Path path,String binding)throws IOException{
        if(!validHash(binding))throw new IOException("Invalid private mirror binding.");
        MirrorLedger ledger=new MirrorLedger(path,binding);
        if(!Files.exists(path,LinkOption.NOFOLLOW_LINKS))return ledger;
        if(!Files.isRegularFile(path,LinkOption.NOFOLLOW_LINKS)||Files.isSymbolicLink(path)||
                Files.size(path)>MAX_BYTES)throw new IOException("Private mirror baseline is invalid.");
        try(InputStream raw=SafeFiles.openRegular(path);DataInputStream in=new DataInputStream(new BufferedInputStream(raw))){
            if(in.readInt()!=MAGIC||in.readInt()!=VERSION||!binding.equals(in.readUTF()))
                throw new IOException("The private mirror baseline belongs to a different folder or version.");
            int count=in.readInt();
            if(count<0||count>SafeFiles.MAX_FILES)throw new IOException("Private mirror baseline is invalid.");
            for(int n=0;n<count;n++){
                String relative=SafeFiles.checkedRelative(in.readUTF());
                if(ledger.foldedCommon.put(SafeFiles.fold(relative),relative)!=null||ledger.common.put(relative,readDigest(in))!=null)
                    throw new IOException("Private mirror baseline has duplicate paths.");
            }
            count=in.readInt();
            if(count<0||count>MAX_GENERATED)throw new IOException("Private mirror receipt list is invalid.");
            for(int n=0;n<count;n++){
                String id=in.readUTF();
                if(!validHash(id)||ledger.generated.put(id,readDigest(in))!=null)
                    throw new IOException("Private mirror receipt list is invalid.");
            }
            if(in.read()!=-1)throw new IOException("Private mirror baseline has unexpected data.");
        }catch(EOFException|UTFDataFormatException e){throw new IOException("Private mirror baseline is incomplete.");}
        return ledger;
    }

    private static boolean validHash(String hash){return hash!=null&&hash.matches("[0-9a-f]{64}");}
    private static SafeFiles.Digest readDigest(DataInputStream in)throws IOException{
        long size=in.readLong();String hash=in.readUTF();
        if(size<0||size>SafeFiles.MAX_FILE_SIZE||!validHash(hash))
            throw new IOException("Private mirror baseline contains invalid file metadata.");
        return new SafeFiles.Digest(size,hash);
    }
    private static void writeDigest(DataOutputStream out,SafeFiles.Digest d)throws IOException{
        if(d==null||d.size<0||d.size>SafeFiles.MAX_FILE_SIZE||!validHash(d.sha256))
            throw new IOException("Invalid mirror metadata.");
        out.writeLong(d.size);out.writeUTF(d.sha256);
    }

    SafeFiles.Digest baseline(String relative){return common.get(relative);}
    boolean generatedUnchanged(String docKey,SafeFiles.Digest actual){
        SafeFiles.Digest expected=generated.get(docKey);
        if(expected==null)return false;
        if(expected.same(actual))return true;
        // The user changed an exported copy. Treat it as independent user
        // content, not a generated echo, from now on.
        generated.remove(docKey);dirty=true;return false;
    }
    void common(String relative,SafeFiles.Digest digest)throws IOException{
        SafeFiles.checkedRelative(relative);
        String folded=SafeFiles.fold(relative);
        // A deleted/renamed case variant may have left historical baseline
        // state. Keep only the currently observed canonical spelling.
        String old=foldedCommon.get(folded);
        if(old!=null&&!old.equals(relative)){common.remove(old);dirty=true;}
        SafeFiles.Digest before=common.get(relative);
        if(before==null&&common.size()>=SafeFiles.MAX_FILES)
            throw new IOException("Private mirror baseline is full. Existing copies remain safe.");
        foldedCommon.put(folded,relative);
        if(!digest.same(before)){common.put(relative,digest);dirty=true;}
    }
    void markGenerated(String docKey,SafeFiles.Digest digest)throws IOException{
        if(!validHash(docKey))throw new IOException("Invalid exported copy receipt.");
        if(!generated.containsKey(docKey)&&generated.size()>=MAX_GENERATED){
            // Safe degradation: keep old receipts; this new copy may be seen as
            // independent content on next import, but no file is overwritten.
            return;
        }
        if(!digest.same(generated.get(docKey))){generated.put(docKey,digest);dirty=true;}
    }
    void clearGenerated(String docKey){if(generated.remove(docKey)!=null)dirty=true;}

    void save(DirectorySync sync)throws IOException{
        if(!dirty)return;
        Path parent=path.toAbsolutePath().normalize().getParent();
        if(parent==null||!Files.isDirectory(parent,LinkOption.NOFOLLOW_LINKS)||Files.isSymbolicLink(parent))
            throw new IOException("Private mirror metadata storage is unavailable.");
        Path temp=Files.createTempFile(parent,".offlinebridge-mirror-ledger-",".tmp");
        try{
            try(FileOutputStream file=new FileOutputStream(temp.toFile());
                DataOutputStream out=new DataOutputStream(new BufferedOutputStream(file))){
                out.writeInt(MAGIC);out.writeInt(VERSION);out.writeUTF(binding);
                out.writeInt(common.size());
                for(Map.Entry<String,SafeFiles.Digest> e:common.entrySet()){out.writeUTF(e.getKey());writeDigest(out,e.getValue());}
                out.writeInt(generated.size());
                for(Map.Entry<String,SafeFiles.Digest> e:generated.entrySet()){out.writeUTF(e.getKey());writeDigest(out,e.getValue());}
                out.flush();file.getFD().sync();
            }
            if(Files.size(temp)>MAX_BYTES)throw new IOException("Private mirror metadata limit exceeded.");
            Files.move(temp,path,StandardCopyOption.ATOMIC_MOVE,StandardCopyOption.REPLACE_EXISTING);
            sync.sync(parent);
            dirty=false;
        }finally{Files.deleteIfExists(temp);}
    }
}
