package org.offlinebridge.app;

import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.*;

/** Immutable native incoming-offer review model. No Android, storage or network
 * dependency: review state cannot itself accept an offer. The Activity must
 * re-read the actual authenticated offer and compare this exact snapshot before
 * invoking the core's separate accept action. */
final class OfferReview {
    static final int MAX_FILES=512, PAGE_SIZE=24;
    static final long MAX_TOTAL=128L<<30;
    private static final String EMPTY_HASH="e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855";
    static final String SPACING_LEGEND="Exact path labels use quotes; spaces are shown as \\u0020, non-breaking spaces as \\u00A0. The actual filenames are unchanged.";
    private static final char[] HEX="0123456789ABCDEF".toCharArray();

    static final class Entry {
        final String path,sha256;final long size;
        Entry(String path,long size,String sha256){this.path=path;this.size=size;this.sha256=sha256;}
    }
    static final class Snapshot {
        final String id,peerId,profile,profileId,status,digest;final int count;final long total;final List<Entry> entries;
        Snapshot(String id,String peerId,String profile,String profileId,String status,int count,long total,List<Entry> entries,String digest){this.id=id;this.peerId=peerId;this.profile=profile;this.profileId=profileId;this.status=status;this.count=count;this.total=total;this.entries=Collections.unmodifiableList(new ArrayList<>(entries));this.digest=digest;}
        boolean linked(){return !profile.isEmpty()||!profileId.isEmpty();}
        int pageCount(){return (count+PAGE_SIZE-1)/PAGE_SIZE;}
        List<Entry> page(int i){if(i<0||i>=pageCount())throw new IllegalArgumentException("Unknown review page");return entries.subList(i*PAGE_SIZE,Math.min(count,(i+1)*PAGE_SIZE));}
        void checkSummary(String expectedId,String expectedPeer,String expectedProfile,String expectedProfileId,int expectedCount,long expectedTotal)throws IOException{
            if(!id.equals(expectedId)||!peerId.equals(expectedPeer)||!profile.equals(expectedProfile)||!profileId.equals(expectedProfileId)||count!=expectedCount||total!=expectedTotal)throw new IOException("The incoming offer changed. Review it again before accepting.");
        }
        boolean matches(Snapshot fresh){return fresh!=null&&id.equals(fresh.id)&&peerId.equals(fresh.peerId)&&profile.equals(fresh.profile)&&profileId.equals(fresh.profileId)&&status.equals(fresh.status)&&count==fresh.count&&total==fresh.total&&digest.equals(fresh.digest);}
    }

    static Snapshot complete(String id,String peerId,String profile,String profileId,String status,boolean truncated,int count,long declaredTotal,List<Entry> files)throws IOException{
        return checked(id,peerId,profile,profileId,status,"pending",truncated,count,declaredTotal,files);
    }
    /** A linked review must bind the actual completed private transfer. */
    static Snapshot completedReceipt(String id,String peerId,String profile,String profileId,String status,boolean truncated,int count,long declaredTotal,List<Entry> files)throws IOException{
        if(profile==null||profile.isEmpty()||profileId==null||!profileId.matches("[A-Za-z0-9_-]{16,96}"))throw new IOException("The completed receipt is not bound to an authorized folder link.");
        return checked(id,peerId,profile,profileId,status,"completed",truncated,count,declaredTotal,files);
    }
    private static Snapshot checked(String id,String peerId,String profile,String profileId,String status,String requiredStatus,boolean truncated,int count,long declaredTotal,List<Entry> files)throws IOException{
        if(id==null||!id.matches("[A-Za-z0-9_-]{16,96}")||peerId==null||!peerId.matches("[0-9a-f]{64}")||profile==null||profileId==null||profile.length()>256||profileId.length()>128||!requiredStatus.equals(status))throw new IOException("This offer no longer has the reviewed "+requiredStatus+" identity.");
        if(truncated||files==null||count<1||count>MAX_FILES||files.size()!=count||declaredTotal<0||declaredTotal>MAX_TOTAL)throw new IOException("The complete incoming manifest is unavailable; no partial offer can be accepted.");
        MessageDigest hash;
        try{hash=MessageDigest.getInstance("SHA-256");}catch(NoSuchAlgorithmException unavailable){throw new IOException("Manifest verification unavailable.");}
        put(hash,"OfflineBridge native incoming manifest review v2");put(hash,status);put(hash,id);put(hash,peerId);put(hash,profile);put(hash,profileId);putLong(hash,count);putLong(hash,declaredTotal);
        long sum=0;Set<String> exactPaths=new HashSet<>();
        for(Entry file:files){
            if(file==null||file.sha256==null||!file.sha256.matches("[0-9a-f]{64}")||file.size<0||file.size>SafeFiles.MAX_FILE_SIZE||file.size>MAX_TOTAL-sum||file.size==0&&!EMPTY_HASH.equals(file.sha256))throw new IOException("The incoming manifest contains invalid file metadata.");
            SafeFiles.checkedRelative(file.path);if(!exactPaths.add(file.path))throw new IOException("The incoming manifest contains a duplicate exact path.");sum+=file.size;
            put(hash,file.path);putLong(hash,file.size);put(hash,file.sha256);
        }
        if(sum!=declaredTotal)throw new IOException("The incoming manifest byte total changed. Review it again.");
        return new Snapshot(id,peerId,profile,profileId,status,count,sum,files,SafeFiles.hex(hash.digest()));
    }
    static void put(MessageDigest h,String value){byte[] bytes=value.getBytes(StandardCharsets.UTF_8);h.update(ByteBuffer.allocate(4).putInt(bytes.length).array());h.update(bytes);}
    static void putLong(MessageDigest h,long value){h.update(ByteBuffer.allocate(8).putLong(value).array());}

    /** Display-only exact representation. A valid portable path cannot contain
     * a backslash or straight quote, so escape sequences cannot collide with
     * literal path characters. Never pass these labels back to I/O or APIs. */
    static String label(String raw){
        if(raw==null)return "(unavailable)";
        StringBuilder out=new StringBuilder("\"");
        for(int i=0;i<raw.length();){int cp=raw.codePointAt(i);i+=Character.charCount(cp);
            if(Character.isWhitespace(cp)||Character.isSpaceChar(cp)||Character.isISOControl(cp)||Character.getType(cp)==Character.FORMAT||Character.getType(cp)==Character.SURROGATE){
                if(cp<=0xffff){out.append("\\u");for(int shift=12;shift>=0;shift-=4)out.append(HEX[(cp>>>shift)&15]);}
                else out.append("\\u{").append(Integer.toHexString(cp).toUpperCase(Locale.ROOT)).append('}');
            }else if(cp=='\\'||cp=='\"')out.append('\\').appendCodePoint(cp);else out.appendCodePoint(cp);
        }
        return out.append('"').toString();
    }
    static boolean hasSpacing(String raw){return raw!=null&&raw.codePoints().anyMatch(cp->Character.isWhitespace(cp)||Character.isSpaceChar(cp));}

    static final class Session {
        final Snapshot snapshot;private final boolean[] viewed;private boolean cancelled,approved,consumed;
        Session(Snapshot snapshot){this.snapshot=Objects.requireNonNull(snapshot);viewed=new boolean[snapshot.pageCount()];}
        int pages(){return viewed.length;}
        boolean viewed(int page){return page>=0&&page<viewed.length&&viewed[page];}
        boolean canOpen(int page){return !cancelled&&!approved&&page>=0&&page<viewed.length&&(page==0||viewed[page-1]);}
        boolean markVisible(int page){if(!canOpen(page))return false;viewed[page]=true;return true;}
        boolean complete(){if(cancelled)return false;for(boolean seen:viewed)if(!seen)return false;return true;}
        boolean canApprove(int page,boolean explicitAck){return !approved&&page==viewed.length-1&&explicitAck&&complete();}
        boolean approve(int page,boolean explicitAck){if(!canApprove(page,explicitAck))return false;approved=true;return true;}
        boolean permitsFresh(Snapshot fresh){if(!approved||cancelled||consumed)return false;consumed=true;return snapshot.matches(fresh);}
        void cancel(){cancelled=true;}
    }
}
