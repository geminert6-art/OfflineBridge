package org.offlinebridge.app;

import java.io.*;
import java.nio.channels.Channels;
import java.nio.channels.SeekableByteChannel;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.nio.file.attribute.BasicFileAttributes;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.*;
import java.util.concurrent.atomic.AtomicBoolean;

/** Cross-platform path policy and bounded streaming over app-owned files. */
final class SafeFiles {
    static final int MAX_FILES = 16384;
    static final int MAX_DEPTH = 32;
    static final int MAX_ENTRIES = 65536;
    static final int MAX_COMPONENT_BYTES = 240;
    static final int MAX_PATH_BYTES = 1024;
    static final long MAX_FILE_SIZE = 64L << 30;
    static final long MAX_TREE_BYTES = 16L << 40;
    static final int BUFFER_SIZE = 256 << 10;

    static final class Digest {
        final long size;
        final String sha256;
        Digest(long size, String sha256) { this.size = size; this.sha256 = sha256; }
        boolean same(Digest other) { return other != null && size == other.size && sha256.equals(other.sha256); }
    }
    static final class Entry {
        final String relative;
        final Path path;
        final long size;
        Entry(String relative, Path path, long size) { this.relative = relative; this.path=path; this.size=size; }
    }

    static void checkCancel(AtomicBoolean cancel) throws InterruptedIOException {
        if (cancel != null && cancel.get() || Thread.currentThread().isInterrupted()) {
            throw new InterruptedIOException("Operation cancelled");
        }
    }

    static boolean internal(String name) {
        String s = name.toLowerCase(Locale.ROOT);
        return s.equals(".offlinebridge") || s.startsWith(".offlinebridge-") || s.startsWith(".offlinebridge.");
    }

    static String checkedComponent(String part) throws IOException {
        if (part == null || part.isEmpty() || part.equals(".") || part.equals("..")
                || part.endsWith(".") || part.endsWith(" ") || internal(part)
                || part.getBytes(StandardCharsets.UTF_8).length > MAX_COMPONENT_BYTES) {
            throw new IOException("A file or folder name is not portable");
        }
        for (int i=0; i<part.length();) {
            int cp=part.codePointAt(i); i+=Character.charCount(cp);
            if (Character.isISOControl(cp) || Character.getType(cp)==Character.FORMAT
                    || Character.getType(cp)==Character.SURROGATE
                    || cp==0x2028 || cp==0x2029 || cp==0xfffd
                    || "\\/:*?\"<>|".indexOf(cp)>=0) {
                throw new IOException("A file or folder name contains unsupported characters");
            }
        }
        String base = part.split("\\.",2)[0].replaceAll(" +$", "").toUpperCase(Locale.ROOT);
        if (Arrays.asList("CON","PRN","AUX","NUL","CONIN$","CONOUT$","CLOCK$").contains(base)
                || (base.matches("(COM|LPT)[0-9¹²³]"))) {
            throw new IOException("A reserved device name cannot be synchronized");
        }
        return part;
    }

    static String checkedRelative(String path) throws IOException {
        if (path == null || path.isEmpty() || path.getBytes(StandardCharsets.UTF_8).length > MAX_PATH_BYTES)
            throw new IOException("A file path is too long");
        String[] pieces = path.split("/",-1);
        if (pieces.length > MAX_DEPTH) throw new IOException("Folder nesting exceeds the safe limit");
        for (String piece: pieces) checkedComponent(piece);
        return path;
    }

    // A conservative Unicode fold; also treats canonically equivalent names
    // as collisions. This prevents ambiguous paths on commonly used providers.
    static String fold(String value) {
        String n = java.text.Normalizer.normalize(value, java.text.Normalizer.Form.NFKC);
        StringBuilder out = new StringBuilder();
        n.codePoints().forEach(cp -> out.appendCodePoint(Character.toLowerCase(Character.toUpperCase(cp))));
        return out.toString();
    }

    static Path target(Path root, String relative, boolean createParents) throws IOException {
        checkedRelative(relative);
        Path absolute = root.toAbsolutePath().normalize();
        if (!Files.isDirectory(absolute, LinkOption.NOFOLLOW_LINKS) || Files.isSymbolicLink(absolute))
            throw new IOException("Private workspace is unavailable");
        String[] parts = relative.split("/");
        Path parent = absolute;
        for (int i=0; i<parts.length-1; i++) {
            Path next = parent.resolve(parts[i]);
            if (!Files.exists(next, LinkOption.NOFOLLOW_LINKS) && createParents) {
                try { Files.createDirectory(next); } catch (FileAlreadyExistsException ignored) {}
            }
            if (!Files.isDirectory(next, LinkOption.NOFOLLOW_LINKS) || Files.isSymbolicLink(next))
                throw new IOException("A folder is blocked by an existing item");
            parent = next;
        }
        Path result = parent.resolve(parts[parts.length-1]).normalize();
        if (!result.startsWith(absolute) || result.equals(absolute)) throw new IOException("Unsafe workspace path");
        return result;
    }

    static InputStream openRegular(Path p) throws IOException {
        if (!Files.isRegularFile(p, LinkOption.NOFOLLOW_LINKS) || Files.isSymbolicLink(p))
            throw new IOException("Only regular files can be read");
        Set<OpenOption> opts = new HashSet<>();
        opts.add(StandardOpenOption.READ); opts.add(LinkOption.NOFOLLOW_LINKS);
        SeekableByteChannel channel = Files.newByteChannel(p, opts);
        return Channels.newInputStream(channel);
    }

    static Digest copy(InputStream input, OutputStream output, long expected, AtomicBoolean cancel) throws IOException {
        MessageDigest md;
        try { md = MessageDigest.getInstance("SHA-256"); } catch (NoSuchAlgorithmException e) { throw new AssertionError(e); }
        long total=0;
        byte[] buf = new byte[BUFFER_SIZE];
        while (true) {
            checkCancel(cancel);
            int n=input.read(buf);
            if (n<0) break;
            if (n==0) {
                int one=input.read();
                if (one<0) break;
                buf[0]=(byte)one; n=1;
            }
            if (total > MAX_FILE_SIZE - n || (expected>=0 && total > expected - n))
                throw new IOException("File exceeds its declared or supported size");
            md.update(buf,0,n);
            if (output!=null) output.write(buf,0,n);
            total+=n;
        }
        if (expected>=0 && expected!=total) throw new IOException("File changed or was truncated during copying");
        if (output!=null) output.flush();
        return new Digest(total, hex(md.digest()));
    }

    static Digest hash(Path p, AtomicBoolean cancel) throws IOException {
        long before = Files.size(p);
        try (InputStream in=openRegular(p)) { return copy(in,null,before,cancel); }
    }

    static String hex(byte[] bytes) {
        StringBuilder text = new StringBuilder(bytes.length*2);
        for (byte b: bytes) { text.append(Character.forDigit((b>>>4)&15,16)); text.append(Character.forDigit(b&15,16)); }
        return text.toString();
    }

    // The hash suffix is deterministic so repeated import/export does not
    // generate copies of identical content.
    static String conflictName(String name, String source, String hash, int index) throws IOException {
        checkedComponent(name);
        int dot=name.lastIndexOf('.');
        String stem=dot>0?name.substring(0,dot):name;
        String ext=dot>0?name.substring(dot):"";
        if (ext.getBytes(StandardCharsets.UTF_8).length>32) { stem=name; ext=""; }
        String suffix=" ("+source+" "+hash.substring(0,12)+(index>1?"-"+index:"")+")";
        while ((stem+suffix+ext).getBytes(StandardCharsets.UTF_8).length>MAX_COMPONENT_BYTES) {
            int end=stem.offsetByCodePoints(stem.length(),-1);
            stem=stem.substring(0,end);
        }
        if (stem.isEmpty()) stem="file";
        return checkedComponent(stem+suffix+ext);
    }


    // Generate a conflict component which also fits the complete relative
    // path limit shared with the Go peer protocol.
    static String conflictRelative(String relative,String source,String hash,int index)throws IOException {
        checkedRelative(relative);
        int slash=relative.lastIndexOf('/');
        String prefix=slash<0?"":relative.substring(0,slash+1);
        String name=slash<0?relative:relative.substring(slash+1);
        String candidate=conflictName(name,source,hash,index);
        if((prefix+candidate).getBytes(StandardCharsets.UTF_8).length>MAX_PATH_BYTES){
            candidate="ob-"+hash.substring(0,12)+(index>1?"-"+index:"");
        }
        return checkedRelative(prefix+candidate);
    }
    static List<Entry> list(Path root, boolean skipHidden, AtomicBoolean cancel) throws IOException {
        Path absolute=root.toAbsolutePath().normalize();
        if (!Files.isDirectory(absolute, LinkOption.NOFOLLOW_LINKS) || Files.isSymbolicLink(absolute))
            throw new IOException("Private workspace is unavailable");
        List<Entry> files=new ArrayList<>();
        Set<String> folded=new HashSet<>();
        final int[] entries={0};
        final long[] bytes={0};
        Files.walkFileTree(absolute, EnumSet.noneOf(FileVisitOption.class), MAX_DEPTH+1,
                new SimpleFileVisitor<Path>() {
            String rel(Path p) { return absolute.relativize(p).toString().replace(File.separatorChar,'/'); }
            void count() throws IOException {
                checkCancel(cancel);
                if (++entries[0]>MAX_ENTRIES) throw new IOException("Folder contains too many entries");
            }
            void unique(String rel) throws IOException {
                checkedRelative(rel);
                if (!folded.add(fold(rel))) throw new IOException("Folder contains ambiguous case-equivalent names");
            }
            @Override public FileVisitResult preVisitDirectory(Path dir,BasicFileAttributes attrs) throws IOException {
                count();
                if (dir.equals(absolute)) return FileVisitResult.CONTINUE;
                String name=dir.getFileName().toString();
                if (internal(name) || skipHidden && name.startsWith(".")) return FileVisitResult.SKIP_SUBTREE;
                if (attrs.isSymbolicLink()) throw new IOException("Links are not synchronized");
                unique(rel(dir));
                return FileVisitResult.CONTINUE;
            }
            @Override public FileVisitResult visitFile(Path file,BasicFileAttributes attrs) throws IOException {
                count();
                String name=file.getFileName().toString();
                if (internal(name) || skipHidden && name.startsWith(".")) return FileVisitResult.CONTINUE;
                if (!attrs.isRegularFile() || attrs.isSymbolicLink()) throw new IOException("Links or special files are not synchronized");
                String relative=rel(file);
                unique(relative);
                long n=attrs.size();
                if (files.size()>=MAX_FILES || n<0 || n>MAX_FILE_SIZE || bytes[0]>MAX_TREE_BYTES-n)
                    throw new IOException("Folder exceeds supported transfer limits");
                bytes[0]+=n;
                files.add(new Entry(relative,file,n));
                return FileVisitResult.CONTINUE;
            }
        });
        files.sort(Comparator.comparing(f -> f.relative));
        return files;
    }

    interface InboxVisitor { void visit(Entry entry)throws IOException; }

    /** Published Inbox files are independent receipts, not a sync index.
     * Stream exact legal paths without the sync-only count/fold constraints.
     * The destination adapter handles collisions without replacing originals. */
    static void visitInbox(Path root,AtomicBoolean cancel,InboxVisitor visitor)throws IOException{
        Path absolute=root.toAbsolutePath().normalize();
        if(!Files.isDirectory(absolute,LinkOption.NOFOLLOW_LINKS)||Files.isSymbolicLink(absolute))
            throw new IOException("Private Inbox is unavailable");
        Files.walkFileTree(absolute,EnumSet.noneOf(FileVisitOption.class),MAX_DEPTH+1,new SimpleFileVisitor<Path>(){
            String rel(Path p){return absolute.relativize(p).toString().replace(File.separatorChar,'/');}
            @Override public FileVisitResult preVisitDirectory(Path d,BasicFileAttributes a)throws IOException{
                checkCancel(cancel);
                if(d.equals(absolute))return FileVisitResult.CONTINUE;
                if(internal(d.getFileName().toString()))return FileVisitResult.SKIP_SUBTREE;
                checkedRelative(rel(d));
                if(a.isSymbolicLink())throw new IOException("Unexpected link in Inbox");
                return FileVisitResult.CONTINUE;
            }
            @Override public FileVisitResult visitFile(Path f,BasicFileAttributes a)throws IOException{
                checkCancel(cancel);
                if(internal(f.getFileName().toString()))return FileVisitResult.CONTINUE;
                String exact=checkedRelative(rel(f));
                if(!a.isRegularFile()||a.isSymbolicLink()||a.size()<0||a.size()>MAX_FILE_SIZE)
                    throw new IOException("Unsupported file in private Inbox");
                visitor.visit(new Entry(exact,f,a.size()));
                return FileVisitResult.CONTINUE;
            }
        });
    }

    /** Destination is never replaced. Both files must be inside app-private
     * storage; the hard link is the atomic publication point. */
    static void publishNew(Path staged, Path dest) throws IOException {
        if (!Files.isRegularFile(staged,LinkOption.NOFOLLOW_LINKS) || Files.isSymbolicLink(staged))
            throw new IOException("Private staging file is invalid");
        Files.createLink(dest, staged);
        Files.delete(staged);
    }
}
