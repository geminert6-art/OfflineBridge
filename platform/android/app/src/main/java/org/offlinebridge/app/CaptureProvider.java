package org.offlinebridge.app;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.util.UUID;

/** Single-use private capture files. No exported provider or generic file path
 * interface; the camera receives only an explicitly granted random URI. */
public final class CaptureProvider extends ContentProvider {
    static final String AUTHORITY="org.offlinebridge.app.qr";
    static final long MAX_IMAGE=25L<<20;
    private static final String DIRECTORY="offlinebridge-qr";
    static final class Capture {
        final File file;
        final Uri uri;
        Capture(File file,Uri uri) { this.file=file;this.uri=uri; }
    }

    static Capture create(Context context) throws IOException {
        File dir=new File(context.getCacheDir(),DIRECTORY);
        if (!dir.isDirectory() && !dir.mkdir()) throw new IOException("Camera cache unavailable");
        File[] old=dir.listFiles();
        if (old!=null) for (File f:old) {
            if (validName(f.getName()) && f.lastModified()<System.currentTimeMillis()-3600000L) {
                // Only app-generated disposable stale QR cache files.
                f.delete();
            }
        }
        String name=UUID.randomUUID().toString()+".jpg";
        File file=new File(dir,name);
        if (!file.createNewFile()) throw new IOException("Camera cache unavailable");
        Uri uri=new Uri.Builder().scheme("content").authority(AUTHORITY).appendPath("capture").appendPath(name).build();
        return new Capture(file,uri);
    }
    private static boolean validName(String name) {
        return name!=null && name.matches("[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\\.jpg");
    }
    private File file(Uri uri) throws FileNotFoundException {
        if (uri==null || !"content".equals(uri.getScheme()) || !AUTHORITY.equals(uri.getAuthority())
                || uri.getPathSegments().size()!=2 || !"capture".equals(uri.getPathSegments().get(0))
                || !validName(uri.getPathSegments().get(1))) throw new FileNotFoundException("Invalid capture URI");
        File dir=new File(getContext().getCacheDir(),DIRECTORY);
        File file=new File(dir,uri.getPathSegments().get(1));
        try {
            if (!file.getCanonicalFile().getParentFile().equals(dir.getCanonicalFile()) || !file.isFile())
                throw new FileNotFoundException("Capture unavailable");
        } catch (IOException e) { throw new FileNotFoundException("Capture unavailable"); }
        return file;
    }

    @Override public boolean onCreate() { return true; }
    @Override public String getType(Uri uri) { return "image/jpeg"; }
    @Override public ParcelFileDescriptor openFile(Uri uri,String mode) throws FileNotFoundException {
        File file=file(uri);
        int flags;
        switch(mode) {
            case "r": flags=ParcelFileDescriptor.MODE_READ_ONLY; break;
            case "w": case "wt": flags=ParcelFileDescriptor.MODE_WRITE_ONLY|ParcelFileDescriptor.MODE_TRUNCATE; break;
            case "rw": flags=ParcelFileDescriptor.MODE_READ_WRITE; break;
            case "rwt": flags=ParcelFileDescriptor.MODE_READ_WRITE|ParcelFileDescriptor.MODE_TRUNCATE; break;
            default: throw new FileNotFoundException("Unsupported mode");
        }
        return ParcelFileDescriptor.open(file,flags);
    }
    @Override public Cursor query(Uri uri,String[] projection,String selection,String[] args,String order) {
        File f;
        try { f=file(uri); } catch (FileNotFoundException e) { return null; }
        String[] wanted=projection!=null?projection:new String[]{OpenableColumns.DISPLAY_NAME,OpenableColumns.SIZE};
        MatrixCursor c=new MatrixCursor(wanted,1);
        Object[] values=new Object[wanted.length];
        for(int i=0;i<wanted.length;i++) {
            if (OpenableColumns.DISPLAY_NAME.equals(wanted[i])) values[i]="OfflineBridge QR.jpg";
            else if (OpenableColumns.SIZE.equals(wanted[i])) values[i]=f.length();
        }
        c.addRow(values);return c;
    }
    @Override public Uri insert(Uri u,ContentValues v) { throw new UnsupportedOperationException(); }
    @Override public int update(Uri u,ContentValues v,String s,String[] a) { throw new UnsupportedOperationException(); }
    @Override public int delete(Uri u,String s,String[] a) { throw new UnsupportedOperationException(); }
}
