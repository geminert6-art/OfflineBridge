package org.offlinebridge.app;

import java.io.*;
import java.nio.channels.FileChannel;
import java.nio.file.*;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.atomic.AtomicBoolean;

public final class MirrorLedgerTest {
    private static int checks=0;
    static void check(boolean truth,String name){checks++;if(!truth)throw new AssertionError(name);}
    interface Run{void run()throws Exception;}
    static void reject(Run run,String name)throws Exception{checks++;try{run.run();}catch(IOException expected){return;}throw new AssertionError(name);}
    static SafeFiles.Digest digest(String s)throws Exception {
        byte[] b=s.getBytes(StandardCharsets.UTF_8);return SafeFiles.copy(new ByteArrayInputStream(b),null,b.length,null);
    }
    static void sync(Path dir)throws IOException{try(FileChannel c=FileChannel.open(dir,StandardOpenOption.READ)){c.force(true);}}
    static Path stage(Path root,String name,String content)throws Exception {
        Path p=root.resolve(name);try(FileOutputStream f=new FileOutputStream(p.toFile())){f.write(content.getBytes(StandardCharsets.UTF_8));f.getFD().sync();}return p;
    }
    public static void main(String[] args)throws Exception{
        SafeFiles.Digest a=digest("common"), b=digest("android changed"), c=digest("peer changed");
        check(MirrorLedger.decide(null,a,null,true,false)==MirrorLedger.Change.ADD,"initial add");
        check(MirrorLedger.decide(null,a,a,true,false)==MirrorLedger.Change.SAME,"same establishes common");
        check(MirrorLedger.decide(a,b,a,true,false)==MirrorLedger.Change.ANDROID_EDIT,"one-sided Android edit");
        check(MirrorLedger.decide(a,a,c,true,false)==MirrorLedger.Change.MIRROR_EDIT,"keep peer edit");
        check(MirrorLedger.decide(a,b,c,true,false)==MirrorLedger.Change.CONFLICT,"both changed conflict");
        check(MirrorLedger.decide(null,b,a,true,false)==MirrorLedger.Change.CONFLICT,"initial differing path");
        check(MirrorLedger.decide(a,b,a,false,false)==MirrorLedger.Change.CONFLICT,"case mismatch never replaces");
        check(MirrorLedger.decide(a,a,a,false,false)==MirrorLedger.Change.CASE_MATCH,"case match no duplicate");
        check(MirrorLedger.decide(a,b,null,true,true)==MirrorLedger.Change.CONFLICT,"directory collision");
        Path outer=Files.createTempDirectory("ob-mirror-ledger-test");
        Path ledgerPath=outer.resolve("baseline");
        String binding=MirrorLedger.key("synthetic tree");
        String echo=MirrorLedger.key("generated document id");
        MirrorLedger l=MirrorLedger.open(ledgerPath,binding);
        l.common("nested/x.txt",a);l.markGenerated(echo,b);l.save(MirrorLedgerTest::sync);
        MirrorLedger q=MirrorLedger.open(ledgerPath,binding);
        check(q.baseline("nested/x.txt").same(a),"durable common roundtrip");
        check(q.generatedUnchanged(echo,b),"generated same copy skipped");
        check(!q.generatedUnchanged(echo,c),"edited generated copy becomes user content");
        q.save(MirrorLedgerTest::sync);
        check(!MirrorLedger.open(ledgerPath,binding).generatedUnchanged(echo,b),"edited marker durable removal");
        reject(()->MirrorLedger.open(ledgerPath,MirrorLedger.key("unrelated tree")),"cannot retarget baseline");
        q.common("nested/X.txt",b);q.save(MirrorLedgerTest::sync);
        check(MirrorLedger.open(ledgerPath,binding).baseline("nested/x.txt")==null,"case spelling reconciled");
        Path corrupt=outer.resolve("corrupt");Files.write(corrupt,new byte[]{1,2,3});
        reject(()->MirrorLedger.open(corrupt,binding),"corrupt ledger fails closed");
        Path mirror=Files.createDirectory(outer.resolve("mirror")),history=outer.resolve("history"),stages=Files.createDirectory(outer.resolve("stages"));
        Path original=stage(mirror,"file.txt","common"), staged=stage(stages,"incoming","android changed");
        MirrorFiles.HistoryBudget budget=new MirrorFiles.HistoryBudget(history,null);
        MirrorFiles.Publisher publisher=(temp,kind,relative)->SafeFiles.publishNew(temp,SafeFiles.target(history,relative,true));
        Path backup=MirrorFiles.replaceRetaining(mirror,history,staged,original,"file.txt",a,b,null,MirrorLedgerTest::sync,budget,publisher);
        check(SafeFiles.hash(backup,null).same(a),"previous bytes retained");
        check(SafeFiles.hash(original,null).same(b),"private canonical updated");
        check(!Files.exists(staged),"atomic stage consumed");
        Path next=stage(stages,"next","peer changed");
        reject(()->MirrorFiles.replaceRetaining(mirror,history,next,original,"file.txt",a,c,null,MirrorLedgerTest::sync,budget,publisher),"stale common cannot overwrite");
        check(SafeFiles.hash(original,null).same(b)&&SafeFiles.hash(next,null).same(c),"stale failure preserves both");
        reject(()->MirrorFiles.replaceRetaining(mirror,history,next,original,"file.txt",b,c,new AtomicBoolean(true),MirrorLedgerTest::sync,budget,publisher),"cancelled replacement");
        check(SafeFiles.hash(original,null).same(b),"cancel preserves canonical");
        reject(()->MirrorFiles.replaceRetaining(mirror,history,next,original,"file.txt",b,c,null,dir->{throw new IOException("simulated directory fsync failure");},budget,publisher),"fsync failure prevents replacement");
        check(SafeFiles.hash(original,null).same(b)&&SafeFiles.hash(next,null).same(c),"durability failure preserves both");
        try(java.util.stream.Stream<Path> walk=Files.walk(outer)){for(Path p:walk.sorted(java.util.Comparator.reverseOrder()).toArray(Path[]::new))Files.delete(p);}
        System.out.println("Android mirror decision/ledger/recovery checks passed: "+checks);
    }
}
