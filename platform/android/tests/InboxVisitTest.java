package org.offlinebridge.app;
import java.io.*;
import java.nio.file.*;
import java.nio.file.attribute.BasicFileAttributes;
import java.util.*;
import java.util.concurrent.atomic.AtomicBoolean;
public final class InboxVisitTest {
    private static int checks;
    static void yes(boolean b,String s){checks++;if(!b)throw new AssertionError(s);}
    interface Op{void run()throws Exception;}
    static void reject(Op op,String s)throws Exception{
        try{op.run();throw new AssertionError(s);}catch(IOException expected){checks++;}
    }
    public static void main(String[] args)throws Exception{
        Path root=Files.createTempDirectory("ob-inbox-test");
        try{
            Path aliases=Files.createDirectory(root.resolve("aliases"));
            Files.write(aliases.resolve("Notes.txt"),new byte[]{1,2,3});
            if(!Files.exists(aliases.resolve("notes.txt"))){
                Files.write(aliases.resolve("notes.txt"),new byte[]{4,5,6});
                reject(()->SafeFiles.list(aliases,false,null),"old strict fold rejects independent receipts");
                Map<String,String> hashes=new HashMap<>();
                SafeFiles.visitInbox(aliases,null,e->hashes.put(e.relative,SafeFiles.hash(e.path,null).sha256));
                yes(hashes.size()==2&&hashes.containsKey("Notes.txt")&&hashes.containsKey("notes.txt")
                        &&!hashes.get("Notes.txt").equals(hashes.get("notes.txt")),"preserves exact case-distinct received bytes");
                yes(Files.readAllBytes(aliases.resolve("Notes.txt"))[0]==1&&Files.readAllBytes(aliases.resolve("notes.txt"))[0]==4,
                        "visitor does not mutate files");
            }else System.out.println("Case-distinct branch unavailable on case-insensitive fixture filesystem");
            Path inbox=Files.createDirectory(root.resolve("many"));
            Path partial=Files.createDirectory(inbox.resolve(".offlinebridge-partials-test"));
            Files.createFile(partial.resolve("0000.part"));
            for(int i=0;i<SafeFiles.MAX_FILES+1;i++){
                Path dir=inbox.resolve("dir"+(i/512));Files.createDirectories(dir);Files.createFile(dir.resolve("f"+i));
            }
            reject(()->SafeFiles.list(inbox,false,null),"old strict tree cap confirmed");
            int[] count={0};Set<String> found=new HashSet<>();
            SafeFiles.visitInbox(inbox,null,e->{count[0]++;found.add(e.relative);if(e.size!=0)throw new IOException("unexpected fixture bytes");});
            yes(count[0]==SafeFiles.MAX_FILES+1&&found.size()==count[0],"all cumulative receipts beyond strict sync cap enumerated once");
            yes(!found.contains(".offlinebridge-partials-test/0000.part"),"never export partial staging");
            yes(Files.isRegularFile(partial.resolve("0000.part")),"staging not deleted");
            AtomicBoolean stop=new AtomicBoolean();int[] progressed={0};
            reject(()->SafeFiles.visitInbox(inbox,stop,e->{if(++progressed[0]==256)stop.set(true);}),"visit responds to cancellation");
            yes(progressed[0]==256,"no callback after cancellation");
            Path outside=Files.write(root.resolve("secret.dat"),new byte[]{42});
            Path bad=Files.createDirectory(root.resolve("bad"));
            Files.createSymbolicLink(bad.resolve("link.dat"),outside);
            reject(()->SafeFiles.visitInbox(bad,null,e->{throw new AssertionError("unexpected link delivery");}),"never follow app-private symlinks");
        } finally {
            Files.walkFileTree(root,new SimpleFileVisitor<Path>(){
                public FileVisitResult visitFile(Path p,BasicFileAttributes a)throws IOException{Files.delete(p);return FileVisitResult.CONTINUE;}
                public FileVisitResult postVisitDirectory(Path p,IOException e)throws IOException{if(e!=null)throw e;Files.delete(p);return FileVisitResult.CONTINUE;}
            });
        }
        System.out.println("Private Inbox streaming: "+checks+" checks passed");
    }
}
