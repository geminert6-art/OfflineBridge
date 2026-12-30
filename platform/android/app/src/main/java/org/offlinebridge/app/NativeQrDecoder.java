package org.offlinebridge.app;

import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.util.JsonReader;
import android.util.JsonToken;
import com.google.zxing.*;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;
import org.json.JSONObject;

import java.io.*;
import java.time.Instant;
import java.util.*;
import java.util.concurrent.atomic.AtomicBoolean;

/** Offline QR decoding from an explicitly granted image or delegated photo.
 * Never opens a URL, starts a peer connection, or scans ambient camera frames. */
final class NativeQrDecoder {
    private static final long MAX_ENCODED=16L<<20;
    private static final int MAX_DIMENSION=1600;
    private static final long MAX_PIXELS=2560000;

    static String decode(Context context,Uri uri,AtomicBoolean cancel)throws Exception{
        if(uri==null||!"content".equals(uri.getScheme()))throw new IOException("Select an Android image document.");
        SafeFiles.checkCancel(cancel);
        // The provider is opened exactly once. Untrusted providers can serve
        // different bytes on subsequent opens; verify bounds and decode pixels
        // from the same bounded private snapshot instead.
        File dir=new File(context.getCacheDir(),"offlinebridge-qr-read");
        if(!dir.isDirectory()&&!dir.mkdir())throw new IOException("Private image cache unavailable.");
        File[] old=dir.listFiles();if(old!=null)for(File f:old)if(f.getName().startsWith("qr-read-")&&f.getName().endsWith(".image")&&f.lastModified()<System.currentTimeMillis()-3600000L)f.delete();
        File snapshot=File.createTempFile("qr-read-",".image",dir);Bitmap bitmap=null;
        try{
            try(InputStream in=context.getContentResolver().openInputStream(uri);OutputStream out=new FileOutputStream(snapshot)){
                if(in==null)throw new IOException("Selected QR image is unavailable.");
                long total=0;byte[] buffer=new byte[65536];int n;
                while((n=in.read(buffer))>=0){SafeFiles.checkCancel(cancel);if(n==0)throw new IOException("Selected image stream did not make progress.");if(total>MAX_ENCODED-n)throw new IOException("QR image is too large (16 MiB maximum).");out.write(buffer,0,n);total+=n;}
                if(total==0)throw new IOException("Selected QR image is empty.");
            }
            SafeFiles.checkCancel(cancel);
            BitmapFactory.Options bounds=new BitmapFactory.Options();bounds.inJustDecodeBounds=true;BitmapFactory.decodeFile(snapshot.getAbsolutePath(),bounds);
            int width=bounds.outWidth,height=bounds.outHeight;
            if(width<=0||height<=0||width>12000||height>12000||(long)width*height>40_000_000L)throw new IOException("Selected image is unsupported or too large. Crop or downsize the QR first.");
            int sample=1;while((width+sample-1)/sample>MAX_DIMENSION||(height+sample-1)/sample>MAX_DIMENSION||(long)((width+sample-1)/sample)*((height+sample-1)/sample)>MAX_PIXELS)sample*=2;
            SafeFiles.checkCancel(cancel);
            BitmapFactory.Options options=new BitmapFactory.Options();options.inSampleSize=sample;options.inPreferredConfig=Bitmap.Config.ARGB_8888;options.inScaled=false;
            bitmap=BitmapFactory.decodeFile(snapshot.getAbsolutePath(),options);
            if(bitmap==null||bitmap.getWidth()<=0||bitmap.getHeight()<=0||bitmap.getWidth()>MAX_DIMENSION||bitmap.getHeight()>MAX_DIMENSION||(long)bitmap.getWidth()*bitmap.getHeight()>MAX_PIXELS)throw new IOException("QR image could not be decoded safely.");
            width=bitmap.getWidth();height=bitmap.getHeight();int[] pixels=new int[width*height];bitmap.getPixels(pixels,0,width,0,0,width,height);SafeFiles.checkCancel(cancel);
            LuminanceSource source=new RGBLuminanceSource(width,height,pixels);Map<DecodeHintType,Object> hints=new EnumMap<>(DecodeHintType.class);
            hints.put(DecodeHintType.TRY_HARDER,Boolean.TRUE);hints.put(DecodeHintType.CHARACTER_SET,"UTF-8");hints.put(DecodeHintType.POSSIBLE_FORMATS,Collections.singletonList(BarcodeFormat.QR_CODE));
            Result result=null;QRCodeReader reader=new QRCodeReader();
            try{result=reader.decode(new BinaryBitmap(new HybridBinarizer(source)),hints);}catch(ReaderException first){reader.reset();try{result=reader.decode(new BinaryBitmap(new HybridBinarizer(source.invert())),hints);}catch(ReaderException ignored){}}
            if(result==null||result.getText()==null)throw new IOException("No readable QR invitation found. Use a sharper photo or paste the invitation.");
            String payload=result.getText();reviewPayload(payload);return payload;
        }catch(OutOfMemoryError e){throw new IOException("The selected QR image could not fit safely in memory.");}
        finally{if(bitmap!=null)bitmap.recycle();snapshot.delete();}
    }
    /** Parse strict case-sensitive fields; submit only a reconstructed canonical
     * validated invitation. The Go core independently validates and pins it. */
    static JSONObject reviewPayload(String raw)throws Exception{
        if(raw==null||raw.isEmpty()||raw.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>4096)throw new IOException("Invitation data is invalid.");
        JSONObject inv;try{inv=parseExact(raw);}catch(Exception e){throw new IOException("This QR or text has malformed, unknown or duplicate invitation fields.");}
        JSONObject device=inv.optJSONObject("device");
        if(!exactKeys(inv,"version","device","address","token","expiresAt")||device==null||!exactKeys(device,"id","name"))throw new IOException("Invitation fields are invalid or ambiguous.");
        String address=inv.getString("address"),token=inv.getString("token");
        if(inv.getInt("version")!=1||!device.getString("id").matches("[0-9a-f]{64}")||!token.matches("[A-Za-z0-9_-]{43}")||!validLocalAddress(address))throw new IOException("This is not a valid OfflineBridge invitation.");
        try{byte[] decoded=Base64.getUrlDecoder().decode(token);try{if(decoded.length!=32||!Base64.getUrlEncoder().withoutPadding().encodeToString(decoded).equals(token))throw new IOException("Invitation token is invalid.");}finally{Arrays.fill(decoded,(byte)0);}}catch(IllegalArgumentException invalid){throw new IOException("Invitation token is invalid.");}
        String name=device.getString("name");
        if(name.isEmpty()||name.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>128||!name.equals(name.trim())||Character.isWhitespace(name.codePointAt(0))||Character.isSpaceChar(name.codePointAt(0))||Character.isWhitespace(name.codePointBefore(name.length()))||Character.isSpaceChar(name.codePointBefore(name.length()))||name.codePoints().anyMatch(cp->Character.isISOControl(cp)||Character.getType(cp)==Character.FORMAT||Character.getType(cp)==Character.SURROGATE||Character.getType(cp)==Character.LINE_SEPARATOR||Character.getType(cp)==Character.PARAGRAPH_SEPARATOR))throw new IOException("Invitation device name is invalid.");
        String expiry=inv.getString("expiresAt");try{if(!Instant.parse(expiry).isAfter(Instant.now()))throw new IOException("This invitation has expired. Ask for a new one.");}catch(java.time.format.DateTimeParseException e){throw new IOException("Invitation expiry is invalid.");}
        return new JSONObject().put("version",1).put("device",new JSONObject().put("id",device.getString("id")).put("name",name)).put("address",address).put("token",token).put("expiresAt",expiry);
    }
    private static boolean exactKeys(JSONObject object,String... expected){if(object.length()!=expected.length)return false;for(String field:expected)if(!object.has(field))return false;return true;}
    private static String exactString(JsonReader reader)throws IOException{if(reader.peek()!=JsonToken.STRING)throw new IOException("Invitation text field is invalid.");return reader.nextString();}
    private static JSONObject parseExact(String raw)throws Exception{
        try(JsonReader reader=new JsonReader(new StringReader(raw))){
            reader.setLenient(false);JSONObject out=new JSONObject();Set<String> seen=new HashSet<>();reader.beginObject();
            while(reader.hasNext()){
                String field=reader.nextName();if(!seen.add(field))throw new IOException("Duplicate invitation field.");
                switch(field){
                    case "version":if(reader.peek()!=JsonToken.NUMBER||!"1".equals(reader.nextString()))throw new IOException("Invalid invitation version.");out.put(field,1);break;
                    case "device":{JSONObject device=new JSONObject();Set<String> fields=new HashSet<>();reader.beginObject();while(reader.hasNext()){String nested=reader.nextName();if(!fields.add(nested)||!(nested.equals("id")||nested.equals("name")))throw new IOException("Invalid invitation device field.");device.put(nested,exactString(reader));}reader.endObject();if(fields.size()!=2)throw new IOException("Incomplete invitation device.");out.put(field,device);break;}
                    case "address":case "token":case "expiresAt":out.put(field,exactString(reader));break;
                    default:throw new IOException("Unknown invitation field.");
                }
            }
            reader.endObject();if(seen.size()!=5||reader.peek()!=JsonToken.END_DOCUMENT)throw new IOException("Incomplete or trailing invitation data.");return out;
        }
    }
    private static boolean validLocalAddress(String address){
        if(address==null||!address.matches("[0-9]{1,3}(\\.[0-9]{1,3}){3}:[0-9]{1,5}"))return false;
        String[] parts=address.split(":",2),octets=parts[0].split("\\.");
        try{int[] ip=new int[4];for(int i=0;i<4;i++){ip[i]=Integer.parseInt(octets[i]);if(ip[i]>255||!Integer.toString(ip[i]).equals(octets[i]))return false;}int port=Integer.parseInt(parts[1]);if(port<1||port>65535||!Integer.toString(port).equals(parts[1]))return false;
            return ip[0]==10||ip[0]==172&&ip[1]>=16&&ip[1]<=31||ip[0]==192&&ip[1]==168||ip[0]==169&&ip[1]==254||ip[0]==127;
        }catch(NumberFormatException e){return false;}
    }
}
