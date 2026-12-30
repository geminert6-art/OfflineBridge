package org.offlinebridge.app;

import java.io.*;
import java.nio.file.*;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.atomic.AtomicBoolean;

public final class SafeFilesTest {
    static int checks=0;
    static void check(boolean value,String label) { checks++; if (!value) throw new AssertionError(label); }
    interface Run { void run() throws Exception; }
    static void rejects(Run run,String label) throws Exception {
        checks++; try { run.run(); } catch (IOException expected) { return; }
        throw new AssertionError(label);
    }
    public static void main(String[] args) throws Exception {
        for (String bad: new String[]{"../x","a/../x","/a","a//b","a\\b","a:b","CON","con.txt","LPT².txt","abc.","abc ","a/.offlinebridge/file","x\u202eexe","a\u0000x","a?"}) {
            rejects(()->SafeFiles.checkedRelative(bad),"reject "+bad);
        }
        check(SafeFiles.checkedRelative("my folder/你好.txt").equals("my folder/你好.txt"),"unicode path");
        check(SafeFiles.fold("HELLO").equals(SafeFiles.fold("hello")),"case fold");
        check(SafeFiles.fold("Σ").equals(SafeFiles.fold("ς")),"sigma fold");
        byte[] data="hello".getBytes(StandardCharsets.UTF_8);
        SafeFiles.Digest d=SafeFiles.copy(new ByteArrayInputStream(data),null,data.length,new AtomicBoolean());
        check(d.size==5 && d.sha256.equals("2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"),"sha256");
        rejects(()->SafeFiles.copy(new ByteArrayInputStream(data),null,4,null),"overrun");
        rejects(()->SafeFiles.copy(new ByteArrayInputStream(data),null,6,null),"short");
        rejects(()->SafeFiles.copy(new ByteArrayInputStream(data),null,5,new AtomicBoolean(true)),"cancel");
        Path sandbox=Files.createTempDirectory("ob-safe-test");
        Path mirror=Files.createDirectory(sandbox.resolve("mirror"));
        Path outside=Files.createDirectory(sandbox.resolve("outside"));
        Files.createSymbolicLink(mirror.resolve("link"),outside);
        rejects(()->SafeFiles.target(mirror,"link/x",true),"symlink parent");
        Files.delete(mirror.resolve("link"));
        Path dst=SafeFiles.target(mirror,"x/file.txt",true);
        Path staged=Files.write(sandbox.resolve("staged"),data);
        SafeFiles.publishNew(staged,dst);
        check(!Files.exists(staged)&&SafeFiles.hash(dst,null).same(d),"atomic publish");
        Path another=Files.write(sandbox.resolve("another"),"world".getBytes(StandardCharsets.UTF_8));
        rejects(()->SafeFiles.publishNew(another,dst),"no clobber");
        check(SafeFiles.hash(dst,null).same(d),"original preserved");
        check(SafeFiles.list(mirror,false,null).size()==1,"walk");
        Files.write(mirror.resolve(".offlinebridge-part"),new byte[0]);
        check(SafeFiles.list(mirror,true,null).size()==1,"internal exclusion");
        String c=SafeFiles.conflictName("a.txt","Android",d.sha256,1);
        check(c.equals("a (Android 2cf24dba5fb0).txt"),"stable conflict name");
        // Test leftovers are disposable isolated temp data.
        Files.delete(mirror.resolve(".offlinebridge-part")); Files.delete(dst);
        Files.delete(dst.getParent()); Files.delete(mirror);
        Files.delete(another); Files.delete(outside); Files.delete(sandbox);
        System.out.println("Android pure Java path/stream/publication checks passed: "+checks);
    }
}
