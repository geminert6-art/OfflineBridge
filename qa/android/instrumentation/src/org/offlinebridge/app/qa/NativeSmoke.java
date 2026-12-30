package org.offlinebridge.app.qa;

import android.app.Activity;
import android.app.Instrumentation;
import android.content.Context;
import android.os.Bundle;
import android.util.Base64;
import org.json.*;

import java.io.*;
import java.lang.reflect.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.security.MessageDigest;
import java.util.*;

/**
 * TEST-ONLY, same-signature Android instrumentation. It uses the installed
 * product's actual Java classes and native Go library through the target
 * context; no product debug flag, test route, bundled alternate engine or
 * weakened authentication. Synthetic state is separate from real app state.
 */
public final class NativeSmoke extends Instrumentation {
    private Bundle args;
    private String phase="initialization";
    private int checks;
    private Class<?> mobile;

    @Override public void onCreate(Bundle arguments){
        super.onCreate(arguments);args=arguments==null?new Bundle():arguments;start();
    }
    private void check(boolean ok,String label)throws Exception {
        checks++;
        if(!ok)throw new AssertionError(label);
    }
    private static Object call(Class<?> cls,String name,Class<?>[] types,Object... values)throws Exception {
        try{return cls.getMethod(name,types).invoke(null,values);}
        catch(InvocationTargetException e){Throwable cause=e.getCause();if(cause instanceof Exception)throw (Exception)cause;throw e;}
    }
    private Object mobile(String name,Class<?>[] types,Object... values)throws Exception{return call(mobile,name,types,values);}
    private void status(String label,String id,String address){
        Bundle r=new Bundle();r.putString("phase",label);r.putInt("checks",checks);
        if(id!=null)r.putString("testDeviceFingerprint",id);
        if(address!=null)r.putString("testPeerAddress",address);
        sendStatus(1,r);
    }

    @Override public void onStart(){
        Bundle out=new Bundle();
        boolean success=false;
        try{
            Context target=getTargetContext();
            if("true".equals(args.getString("seedInboxAlias","false"))){
                phase="seed disposable native Inbox alias test";
                String folder=seedInboxAlias(target,args.getString("runTag",""));
                out.putString("result","ANDROID_INBOX_ALIAS_FIXTURE_READY");
                out.putString("fixtureFolder",folder);out.putInt("checks",checks);
                finish(Activity.RESULT_OK,out);return;
            }
            ClassLoader loader=target.getClassLoader();
            phase="load installed target classes";
            Class<?> protectorClass=Class.forName("org.offlinebridge.app.NativeKeyProtector",true,loader);
            Class<?> protectorType=Class.forName("mobile.SecretProtector",true,loader);
            mobile=Class.forName("mobile.Mobile",true,loader);
            Class<?> seq=Class.forName("go.Seq",true,loader);
            call(seq,"setContext",new Class<?>[]{Context.class},target.getApplicationContext());
            Object protector=protectorClass.getConstructor().newInstance();
            phase="AndroidKeyStore authenticated envelope";
            Method protect=protectorClass.getMethod("protect",byte[].class);
            Method unprotect=protectorClass.getMethod("unprotect",byte[].class);
            byte[] plain="OfflineBridge synthetic AndroidKeyStore canary".getBytes(StandardCharsets.UTF_8);
            byte[] one=(byte[])protect.invoke(protector,(Object)plain);
            byte[] two=(byte[])protect.invoke(protector,(Object)plain);
            check(!Arrays.equals(plain,one)&&one.length>plain.length,"encrypted identity envelope");
            check(!Arrays.equals(one,two),"fresh AES-GCM nonce");
            check(Arrays.equals(plain,(byte[])unprotect.invoke(protector,(Object)one)),"decrypt canary");
            byte[] tamper=one.clone();tamper[tamper.length-1]^=1;
            try{unprotect.invoke(protector,(Object)tamper);throw new AssertionError("tampered envelope accepted");}
            catch(InvocationTargetException expected){checks++;}
            status("KEYSTORE_CANARY_PASS",null,null);
            mobile("setSecretProtector",new Class<?>[]{protectorType},protector);

            phase="actual Android Go engine";
            String tag=args.getString("runTag","base");
            check(tag.matches("[a-zA-Z0-9_-]{1,24}"),"safe test state tag");
            Path state=new File(target.getNoBackupFilesDir(),"OfflineBridgeInstrumentation-"+tag).toPath();
            String url=(String)mobile("start",new Class<?>[]{String.class,String.class},state.toString(),"Android instrumentation");
            Client client=new Client(url);
            JSONObject first=client.state();
            String id=first.getJSONObject("self").getString("id");
            check(id.matches("[0-9a-f]{64}"),"actual native device fingerprint");
            check("android".equals(first.getString("platform")),"Android platform state");
            check(client.getText("/").contains("OfflineBridge"),"actual embedded web entry");
            check(client.raw("/api/state","GET",null,false,null)==401,"UI requires session cookie");
            check(client.raw("/api/action","POST","{\"action\":\"settings\"}".getBytes(StandardCharsets.UTF_8),true,"http://127.0.0.1:1")==403,"cross-origin UI write denied");
            check(client.rawBootstrap(url)==403,"one-use launch token rejected on replay");
            Path encrypted=state.resolve("identity").resolve("identity.json");
            byte[] envelope=Files.readAllBytes(encrypted);
            check(envelope.length>32&&envelope[0]=='O'&&envelope[1]=='B'&&envelope[2]=='K'&&envelope[3]==1,"persisted AndroidKeyStore envelope format");
            check(!new String(envelope,StandardCharsets.ISO_8859_1).contains("\"privateKey\""),"identity not persisted as plaintext JSON");
            Arrays.fill(envelope,(byte)0);
            mobile("stop",new Class<?>[0]);
            phase="Android identity reopen";
            url=(String)mobile("start",new Class<?>[]{String.class,String.class},state.toString(),"Android instrumentation");
            client=new Client(url);
            JSONObject second=client.state();
            check(id.equals(second.getJSONObject("self").getString("id")),"same identity after engine close/reopen");
            String address=second.getJSONObject("self").getString("address");
            status("ANDROID_ENGINE_KEYSTORE_REOPEN_PASS",id,address);

            if("true".equals(args.getString("qrScenario","false"))){phase="native offline QR image and invitation validation";nativeQrSmoke(target,loader);status("ANDROID_OFFLINE_NATIVE_QR_PASS",id,address);}

            if(!"true".equals(args.getString("skipMirror","false"))){
                phase="Android private mirror filesystem";
                mirrorSmoke(loader,state);
                status("ANDROID_PRIVATE_MIRROR_FS_PASS",id,address);
            }

            String invite64=args.getString("hostInviteB64");
            if(invite64!=null&&!invite64.isEmpty()){
                phase="virtual peer pairing";
                JSONObject invitation=new JSONObject(new String(Base64.decode(invite64,Base64.URL_SAFE|Base64.NO_WRAP|Base64.NO_PADDING),StandardCharsets.UTF_8));
                String hostID=invitation.getJSONObject("device").getString("id");
                client.action(new JSONObject().put("action","pair").put("invitation",invitation));
                status("PAIR_REQUEST_SENT_AWAIT_HOST_APPROVAL",id,address);
                JSONObject paired=waitFor(client,180,s->trusted(s,hostID));
                check(trusted(paired,hostID),"trusted pinned host on Android");
                status("VIRTUAL_PAIR_PASS",id,address);

                phase="Android to host virtual transfer";
                byte[] fixture=new byte[32768];
                for(int i=0;i<fixture.length;i++)fixture[i]=(byte)((i*17+3)%256);
                String fileName="android-native-smoke.bin";
                JSONObject staged=client.stage(fileName,fixture);
                check(sha(fixture).equals(staged.getString("sha256")),"Android local stage hash");
                JSONObject send=client.action(new JSONObject().put("action","send").put("peerId",hostID)
                        .put("files",new JSONArray().put(staged.getString("id"))));
                String job=send.getString("id");
                status("ANDROID_OFFER_SENT_AWAIT_HOST_ACCEPT",id,address);
                JSONObject done=waitFor(client,240,s->completed(s.optJSONArray("transfers"),job));
                check(completed(done.optJSONArray("transfers"),job),"Android outbound completed");
                status("ANDROID_TO_HOST_PASS",id,address);

                phase="host to Android virtual transfer";
                String inboundName=args.getString("inboundName","host-to-android.txt");
                String inboundSHA=args.getString("inboundSHA","");
                if(!inboundSHA.matches("[0-9a-f]{64}"))throw new IOException("test inbound SHA required");
                JSONObject pending=waitFor(client,240,s->matchingOffer(s,hostID,inboundName,inboundSHA)!=null);
                JSONObject offer=matchingOffer(pending,hostID,inboundName,inboundSHA);
                check(offer!=null,"matched exact synthetic inbound offer");
                client.action(new JSONObject().put("action","accept").put("id",offer.getString("id")));
                String offerID=offer.getString("id");
                JSONObject received=waitFor(client,240,s->completed(s.optJSONArray("offers"),offerID));
                check(completed(received.optJSONArray("offers"),offerID),"Android inbound completed");
                byte[] actual=Files.readAllBytes(state.resolve("Inbox").resolve(inboundName));
                check(inboundSHA.equals(sha(actual)),"Android verified private Inbox bytes");
                status("HOST_TO_ANDROID_PASS",id,address);
                if("true".equals(args.getString("syncScenario","false")))linkedFolderSmoke(client,state,id,address,hostID);
            }
            phase="close engine";
            mobile("stop",new Class<?>[0]);
            success=true;
            out.putString("result","ANDROID_NATIVE_SMOKE_PASS");
            out.putInt("checks",checks);
            out.putString("scope",invite64==null?"Android JNI, Keystore, loopback engine, identity persistence":"Android JNI, Keystore, loopback engine, identity persistence, virtual two-way peer transfer");
        } catch(Throwable failure){
            while((failure instanceof InvocationTargetException||failure instanceof java.lang.reflect.UndeclaredThrowableException)&&failure.getCause()!=null)failure=failure.getCause();
            out.putString("result","ANDROID_NATIVE_SMOKE_FAIL");
            out.putString("phase",phase);
            out.putString("failureClass",failure.getClass().getSimpleName());
            StackTraceElement[] trace=failure.getStackTrace();
            if(trace.length>0)out.putString("failureAt",trace[0].getClassName()+"."+trace[0].getMethodName()+":"+trace[0].getLineNumber());
            // This is an isolated synthetic test state. Still redact any
            // launch links/raw paths; actual device data is never inspected.
            String message=failure.getMessage();
            if(message!=null)out.putString("failure",message.replaceAll("open=[A-Za-z0-9_-]+","open=[redacted]")
                    .replaceAll("/data/[^\\s:]+","[private app path]"));
            out.putInt("checks",checks);
            if(mobile!=null)try{mobile("stop",new Class<?>[0]);}catch(Exception ignored){}
        }
        finish(success?Activity.RESULT_OK:Activity.RESULT_CANCELED,out);
    }


    /** Test-only fixture for the real DocumentsUI export flow. Refuse a
     * physical device and any existing fixture path before writing. */
    private String seedInboxAlias(Context target,String tag)throws Exception{
        Process p=new ProcessBuilder("/system/bin/getprop","ro.kernel.qemu").start();
        if(!p.waitFor(3,java.util.concurrent.TimeUnit.SECONDS)){p.destroy();throw new IOException("Emulator check timed out");}
        String emulator;
        try(BufferedReader r=new BufferedReader(new InputStreamReader(p.getInputStream(),StandardCharsets.UTF_8))){
            emulator=r.readLine();
        }
        check(p.exitValue()==0&&"1".equals(emulator),"disposable emulator only");
        check(tag!=null&&tag.matches("[A-Za-z0-9_-]{1,24}"),"explicit safe fixture tag required");
        Path base=target.getNoBackupFilesDir().toPath().toAbsolutePath().normalize();
        Path state=base.resolve("OfflineBridge"),inbox=state.resolve("Inbox");
        for(Path dir:new Path[]{base,state,inbox}){
            if(!Files.exists(dir,LinkOption.NOFOLLOW_LINKS))Files.createDirectory(dir);
            check(Files.isDirectory(dir,LinkOption.NOFOLLOW_LINKS)&&!Files.isSymbolicLink(dir),"app-owned regular QA directory");
        }
        String folder="QA-case-"+tag;
        Path dir=Files.createDirectory(inbox.resolve(folder));
        byte[] a={1,2,3},b={4,5,6};
        Path upper=dir.resolve("Notes.txt"),lower=dir.resolve("notes.txt");
        Files.write(upper,a,StandardOpenOption.CREATE_NEW,StandardOpenOption.WRITE);
        check(!Files.exists(lower,LinkOption.NOFOLLOW_LINKS),"case-distinct app-private filesystem required");
        Files.write(lower,b,StandardOpenOption.CREATE_NEW,StandardOpenOption.WRITE);
        check(Arrays.equals(a,Files.readAllBytes(upper))&&Arrays.equals(b,Files.readAllBytes(lower)),
                "two synthetic originals preserved exactly");
        return folder;
    }

    private static Method method(Class<?> c,String name,Class<?>... types)throws Exception{
        Method m=c.getDeclaredMethod(name,types);m.setAccessible(true);return m;
    }

    private void nativeQrSmoke(Context target,ClassLoader loader)throws Exception{
        Class<?> decoder=Class.forName("org.offlinebridge.app.NativeQrDecoder",true,loader);Method review=decoder.getDeclaredMethod("reviewPayload",String.class);review.setAccessible(true);
        String fingerprint=String.join("",Collections.nCopies(64,"a")),token=String.join("",Collections.nCopies(43,"A"));
        JSONObject synthetic=new JSONObject().put("version",1).put("device",new JSONObject().put("id",fingerprint).put("name","Synthetic QR QA")).put("address","10.23.45.67:28400").put("token",token).put("expiresAt",java.time.Instant.now().plusSeconds(120).toString());
        String payload=synthetic.toString();JSONObject reviewed=(JSONObject)review.invoke(null,payload);check(fingerprint.equals(reviewed.getJSONObject("device").getString("id")),"exact synthetic QR fingerprint review");
        JSONObject ambiguous=new JSONObject(payload);ambiguous.getJSONObject("device").put("ID",String.join("",Collections.nCopies(64,"b")));String duplicate=payload.substring(0,payload.length()-1)+",\"version\":1}";
        for(String invalid:new String[]{"https://example.com/",new JSONObject(payload).put("address","8.8.8.8:12345").toString(),new JSONObject(payload).put("expiresAt",java.time.Instant.now().minusSeconds(1).toString()).toString(),ambiguous.toString(),duplicate,payload+" {}"}){
            try{review.invoke(null,invalid);throw new AssertionError("unsafe/non-invitation QR accepted");}catch(InvocationTargetException expected){check(expected.getCause() instanceof IOException,"unsafe/non-invitation QR rejected");}
        }
        Class<?> provider=Class.forName("org.offlinebridge.app.CaptureProvider",true,loader);Method make=provider.getDeclaredMethod("create",Context.class);make.setAccessible(true);Object capture=make.invoke(null,target);Field uriField=capture.getClass().getDeclaredField("uri"),fileField=capture.getClass().getDeclaredField("file");uriField.setAccessible(true);fileField.setAccessible(true);android.net.Uri uri=(android.net.Uri)uriField.get(capture);File file=(File)fileField.get(capture);
        try{Class<?> format=Class.forName("com.google.zxing.BarcodeFormat",true,loader);Object qr=Arrays.stream(format.getEnumConstants()).filter(x->x.toString().equals("QR_CODE")).findFirst().get();Class<?> writerClass=Class.forName("com.google.zxing.qrcode.QRCodeWriter",true,loader);Object writer=writerClass.getConstructor().newInstance();int size=640;Object matrix=writerClass.getMethod("encode",String.class,format,int.class,int.class).invoke(writer,payload,qr,size,size);Method bit=matrix.getClass().getMethod("get",int.class,int.class);
            int[] colors=new int[size*size];for(int y=0;y<size;y++)for(int x=0;x<size;x++)colors[y*size+x]=(Boolean)bit.invoke(matrix,x,y)?0xff000000:0xffffffff;
            android.graphics.Bitmap image=android.graphics.Bitmap.createBitmap(colors,size,size,android.graphics.Bitmap.Config.ARGB_8888);try(OutputStream out=new FileOutputStream(file)){check(image.compress(android.graphics.Bitmap.CompressFormat.PNG,100,out),"synthetic QR bitmap written");}finally{image.recycle();}
            Method decode=decoder.getDeclaredMethod("decode",Context.class,android.net.Uri.class,java.util.concurrent.atomic.AtomicBoolean.class);decode.setAccessible(true);String decoded=(String)decode.invoke(null,target,uri,new java.util.concurrent.atomic.AtomicBoolean());check(payload.equals(decoded),"actual Android offline QR image decoder roundtrip");
        }finally{file.delete();}
    }
    private void mirrorSmoke(ClassLoader loader,Path state)throws Exception{
        // Actual Android private filesystem, not a SAF provider or fake
        // product class. Exercise the exact production mirror helpers.
        Path workspace=Files.createDirectory(state.resolve("NativeMirrorSmoke-"+UUID.randomUUID()));
        Path mirror=state.resolve("AndroidSync"),history=state.resolve("AndroidMirrorHistory"),staging=state.resolve("AndroidSafStaging");
        Files.createDirectories(mirror);Files.createDirectories(history);Files.createDirectories(staging);
        String relative="canary-"+UUID.randomUUID()+".txt";
        byte[] old="synthetic previous Android mirror bytes".getBytes(StandardCharsets.UTF_8);
        byte[] next="synthetic newer Android mirror bytes".getBytes(StandardCharsets.UTF_8);
        Path original=Files.write(mirror.resolve(relative),old);
        Path staged=Files.createTempFile(staging,".offlinebridge-import-",".part");
        try(FileOutputStream f=new FileOutputStream(staged.toFile())){f.write(next);f.getFD().sync();}
        Class<?> safe=Class.forName("org.offlinebridge.app.SafeFiles",true,loader);
        Class<?> digest=Class.forName("org.offlinebridge.app.SafeFiles$Digest",true,loader);
        Class<?> ledger=Class.forName("org.offlinebridge.app.MirrorLedger",true,loader);
        Class<?> sync=Class.forName("org.offlinebridge.app.MirrorLedger$DirectorySync",true,loader);
        Class<?> mirrorFiles=Class.forName("org.offlinebridge.app.MirrorFiles",true,loader);
        Class<?> budgetClass=Class.forName("org.offlinebridge.app.MirrorFiles$HistoryBudget",true,loader);
        Class<?> publisher=Class.forName("org.offlinebridge.app.MirrorFiles$Publisher",true,loader);
        Class<?> saf=Class.forName("org.offlinebridge.app.SafWorkspace",true,loader);
        Class<?> cancelClass=java.util.concurrent.atomic.AtomicBoolean.class;
        Method hash=method(safe,"hash",Path.class,cancelClass);
        Object prior=hash.invoke(null,original,null);
        Object updated=hash.invoke(null,staged,null);
        Method syncDir=method(saf,"syncDirectory",Path.class);
        Object syncProxy=java.lang.reflect.Proxy.newProxyInstance(loader,new Class<?>[]{sync},(proxy,m,args)->{
            if("sync".equals(m.getName())){
                try{syncDir.invoke(null,args[0]);return null;}
                catch(InvocationTargetException e){throw e.getCause();}
            }
            if("toString".equals(m.getName()))return "Android private directory sync test";
            throw new UnsupportedOperationException();
        });
        String key=(String)method(ledger,"key",String.class).invoke(null,"synthetic Android tree");
        Path ledgerPath=workspace.resolve("ledger");
        Object record=method(ledger,"open",Path.class,String.class).invoke(null,ledgerPath,key);
        method(ledger,"common",String.class,digest).invoke(record,relative,prior);
        method(ledger,"save",sync).invoke(record,syncProxy);
        Object reopened=method(ledger,"open",Path.class,String.class).invoke(null,ledgerPath,key);
        Object common=method(ledger,"baseline",String.class).invoke(reopened,relative);
        check((Boolean)method(digest,"same",digest).invoke(common,prior),"actual Android atomic ledger reopen");
        Constructor<?> constructor=budgetClass.getDeclaredConstructor(Path.class,cancelClass);
        constructor.setAccessible(true);Object budget=constructor.newInstance(history,null);
        Object publishProxy=java.lang.reflect.Proxy.newProxyInstance(loader,new Class<?>[]{publisher},(proxy,m,a)->{
            if("publish".equals(m.getName())){
                mobile("publishPrivateFile",new Class<?>[]{String.class,String.class,String.class},
                        ((Path)a[0]).getFileName().toString(),(String)a[1],(String)a[2]);
                return null;
            }
            if("toString".equals(m.getName()))return "Android held-root no-replace publisher";
            throw new UnsupportedOperationException();
        });
        mobile("beginMirrorOperation",new Class<?>[0]);
        try{
            // The actual Android Go no-clobber publisher must refuse an
            // existing private destination and leave old and staged bytes.
            Path blocked=Files.createTempFile(staging,".offlinebridge-import-",".part");
            Files.write(blocked,next);
            boolean refused=false;
            try{mobile("publishPrivateFile",new Class<?>[]{String.class,String.class,String.class},blocked.getFileName().toString(),"mirror",relative);}
            catch(Exception expected){refused=true;}
            check(refused&&Files.exists(blocked)&&Arrays.equals(old,Files.readAllBytes(original)),"Android rename no-replace refuses existing target");
            Files.delete(blocked);
            Method replace=method(mirrorFiles,"replaceRetaining",Path.class,Path.class,Path.class,Path.class,String.class,digest,digest,cancelClass,sync,budgetClass,publisher);
            Path backup=(Path)replace.invoke(null,mirror,history,staged,original,relative,prior,updated,null,syncProxy,budget,publishProxy);
            check(Arrays.equals(old,Files.readAllBytes(backup)),"actual Android durable prior version bytes");
            check(Arrays.equals(next,Files.readAllBytes(original)),"actual Android private atomic replacement");
            check(!Files.exists(staged),"actual Android staged file consumed");
            // Remove only the disposable canary copies after verification,
            // so the later linked-folder scenario has a known clean manifest.
            Files.delete(original);Files.delete(backup);
        }finally{mobile("endMirrorOperation",new Class<?>[0]);}
    }
    private void linkedFolderSmoke(Client client,Path state,String id,String address,String hostID)throws Exception{
        phase="Android linked folder grant and common checkpoint";
        final String linkName="Native sync smoke";
        final String relative="sync-native-canary.txt";
        final byte[] old="OfflineBridge common synthetic sync version 1\n".getBytes(StandardCharsets.UTF_8);
        final byte[] next="OfflineBridge updated synthetic sync version 2\n".getBytes(StandardCharsets.UTF_8);
        final Path mirror=state.resolve("AndroidSync");
        Files.write(mirror.resolve(relative),old,StandardOpenOption.CREATE_NEW,StandardOpenOption.WRITE);
        boolean advanced="true".equals(args.getString("advancedScenario","false"));JSONObject create=new JSONObject().put("action","addProfile").put("name",linkName).put("peerId",hostID).put("root","");
        if(advanced){Files.createDirectory(mirror.resolve("private"));Files.write(mirror.resolve("private/local-only.txt"),"Synthetic excluded Android file\n".getBytes(StandardCharsets.UTF_8));create.put("exclusions",new JSONArray().put("private"));}
        JSONObject profile=client.action(create);
        final String profileID=profile.getString("id");
        status("SYNC_LINK_CREATED_AWAIT_HOST",id,address);
        JSONObject initial=null;
        long until=System.currentTimeMillis()+180000;
        while(System.currentTimeMillis()<until){
            try{initial=client.action(new JSONObject().put("action","previewSync").put("id",profileID));break;}
            catch(IOException ignored){Thread.sleep(1500);}
        }
        check(initial!=null&&initial.optJSONArray("actions")!=null&&initial.getJSONArray("actions").length()==0,
                "matching real Android/host link establishes common checkpoint");
        if(advanced)check(profile.optJSONArray("exclusions").length()==1&&!Files.exists(mirror.resolve("private/host-only.txt")),"actual Android matching exclusion policy keeps remote private file out");
        status("SYNC_COMMON_BASELINE_PASS",id,address);

        phase="Android linked folder peer update preview";
        String nextSHA=sha(next);
        JSONObject receivePlan=null;
        until=System.currentTimeMillis()+180000;
        while(System.currentTimeMillis()<until){
            JSONObject candidate=client.action(new JSONObject().put("action","previewSync").put("id",profileID));
            JSONArray actions=candidate.optJSONArray("actions");
            if(actions!=null&&actions.length()==1){
                JSONObject a=actions.getJSONObject(0);
                JSONObject remote=a.optJSONObject("remote");
                if("receive".equals(a.optString("kind"))&&relative.equals(a.optString("path"))&&remote!=null&&nextSHA.equals(remote.optString("sha256"))){
                    receivePlan=candidate;break;
                }
            }
            Thread.sleep(1500);
        }
        check(receivePlan!=null,"one-sided peer edit preview is receive");
        client.action(new JSONObject().put("action","applySync").put("id",profileID).put("planId",receivePlan.getString("planId")));
        status("SYNC_PULL_QUEUED",id,address);
        JSONObject pending=waitFor(client,240,s->matchingOffer(s,hostID,relative,nextSHA)!=null);
        JSONObject offer=matchingOffer(pending,hostID,relative,nextSHA);
        check(offer!=null&&linkName.equals(offer.optString("profile")),"exact linked-folder inbound offer");
        String offerID=offer.getString("id");
        client.action(new JSONObject().put("action","accept").put("id",offerID));
        waitFor(client,240,s->completed(s.optJSONArray("offers"),offerID));
        check(Arrays.equals(old,Files.readAllBytes(mirror.resolve(relative))),"verified receipt did not mutate live mirror before review");
        JSONObject review=client.action(new JSONObject().put("action","reviewIncoming").put("id",offerID));
        JSONArray would=review.getJSONArray("incoming");
        check(would.length()==1&&"replace".equals(would.getJSONObject(0).optString("kind"))&&relative.equals(would.getJSONObject(0).optString("target")),"review authorizes exact one-sided replacement");
        JSONObject applied=client.action(new JSONObject().put("action","commitIncoming").put("profileId",profileID).put("planId",review.getString("planId")));
        check(Arrays.equals(next,Files.readAllBytes(mirror.resolve(relative))),"actual Android linked folder update committed");
        JSONArray versions=applied.optJSONArray("versions");
        check(versions!=null&&versions.length()>0,"actual previous peer-sync version retained");
        String version=versions.getString(0);
        String restored="restored-native-canary.txt";
        client.action(new JSONObject().put("action","restoreVersion").put("profileId",profileID).put("path",relative).put("versionId",version).put("targetPath",restored));
        check(Arrays.equals(old,Files.readAllBytes(mirror.resolve(restored))),"actual previous Android version restored under separate path");
        check(Arrays.equals(next,Files.readAllBytes(mirror.resolve(relative))),"restore did not overwrite current Android file");
        boolean refused=false;
        try{client.action(new JSONObject().put("action","restoreVersion").put("profileId",profileID).put("path",relative).put("versionId",version).put("targetPath",restored));}
        catch(IOException expected){refused=true;}
        check(refused&&Arrays.equals(old,Files.readAllBytes(mirror.resolve(restored))),"restore no-clobber on existing Android path");
        status("ANDROID_LINKED_FOLDER_REPLACE_RESTORE_PASS",id,address);

        phase="Android linked folder outbound add";
        // Remove only the just-created synthetic recovery copy before testing
        // a single new-file preview; restored bytes were independently checked.
        Files.delete(mirror.resolve(restored));
        byte[] added="OfflineBridge synthetic Android linked-folder new file\n".getBytes(StandardCharsets.UTF_8);
        String addedName="android-native-sync-added.txt";
        Files.write(mirror.resolve(addedName),added,StandardOpenOption.CREATE_NEW,StandardOpenOption.WRITE);
        JSONObject outbound=client.action(new JSONObject().put("action","previewSync").put("id",profileID));
        JSONArray changes=outbound.getJSONArray("actions");boolean send=false;
        for(int n=0;n<changes.length();n++){
            JSONObject a=changes.getJSONObject(n);JSONObject local=a.optJSONObject("local");
            if("send".equals(a.optString("kind"))&&addedName.equals(a.optString("path"))&&local!=null&&sha(added).equals(local.optString("sha256")))send=true;
        }
        check(send,"actual Android linked folder new-file send preview");
        client.action(new JSONObject().put("action","applySync").put("id",profileID).put("planId",outbound.getString("planId")));
        status("SYNC_OUTBOUND_QUEUED",id,address);
        waitFor(client,240,s->{
            JSONArray jobs=s.optJSONArray("transfers");if(jobs==null)return false;
            for(int i=0;i<jobs.length();i++){
                JSONObject j=jobs.getJSONObject(i);if(!hostID.equals(j.optString("peerId"))||!"completed".equals(j.optString("status")))continue;
                JSONArray fs=j.optJSONArray("files");if(fs==null)continue;
                for(int k=0;k<fs.length();k++)if(addedName.equals(fs.getJSONObject(k).optString("path")))return true;
            }
            return false;
        });
        checks++;
        status("ANDROID_OUTBOUND_SYNC_TRANSFER_PASS",id,address);
        if(advanced){long deadline=System.currentTimeMillis()+180000;boolean common=false;
            while(System.currentTimeMillis()<deadline){try{JSONObject p=client.action(new JSONObject().put("action","previewSync").put("id",profileID));JSONArray a=p.optJSONArray("actions");boolean outstanding=false;if(a!=null)for(int k=0;k<a.length();k++)if(addedName.equals(a.getJSONObject(k).optString("path")))outstanding=true;if(a!=null&&!outstanding){common=true;break;}}catch(IOException waitingForCommit){}Thread.sleep(1500);}
            check(common,"host and Android new-file checkpoint before local recovery");localRecoverySmoke(client,mirror,profileID,relative,version,old,next);check(!Files.exists(mirror.resolve("private/host-only.txt"))&&Files.exists(mirror.resolve("private/local-only.txt")),"Android excluded paths never entered linked update");status("ANDROID_LOCAL_RECOVERY_AND_EXCLUSIONS_PASS",id,address);}
    }
    private void localRecoverySmoke(Client client,Path mirror,String profile,String relative,String version,byte[] old,byte[] current)throws Exception{
        phase="actual Android scoped local recovery and Safe overlap acknowledgement";JSONObject local=client.action(new JSONObject().put("action","startLocalRecovery"));String grant=local.getString("id");check(local.optBoolean("linkedFolder")&&!local.optBoolean("autoMayShare"),"active manual link local recovery scope");
        JSONObject inventory=client.action(new JSONObject().put("action","historyPaths").put("recoveryId",grant).put("query",relative).put("limit",16));JSONArray paths=inventory.getJSONArray("paths");boolean found=false;for(int n=0;n<paths.length();n++)if(relative.equals(paths.getJSONObject(n).optString("path")))found=true;check(found,"local-only retained path inventory");
        JSONArray versions=client.actionArray(new JSONObject().put("action","listVersions").put("recoveryId",grant).put("path",relative));found=false;for(int n=0;n<versions.length();n++)if(version.equals(versions.getJSONObject(n).optString("id"))&&versions.getJSONObject(n).optBoolean("captured"))found=true;check(found,"local-only retained version review");
        client.action(new JSONObject().put("action","closeLocalRecovery").put("recoveryId",grant));try{client.action(new JSONObject().put("action","historyPaths").put("recoveryId",grant));throw new AssertionError("closed recovery remained valid");}catch(IOException expected){checks++;}
        client.action(new JSONObject().put("action","setAutoMode").put("profileId",profile).put("autoMode","safe").put("confirmAuto",true));JSONObject safe=client.action(new JSONObject().put("action","startLocalRecovery"));String safeGrant=safe.getString("id");check(safe.optBoolean("linkedFolder")&&safe.optBoolean("autoMayShare"),"overlapping active Safe link reported before restore");
        String target="local-recovery-ack.txt";JSONObject restore=new JSONObject().put("action","restoreVersion").put("recoveryId",safeGrant).put("path",relative).put("versionId",version).put("targetPath",target);try{client.action(restore);throw new AssertionError("Safe overlap restore without acknowledgement succeeded");}catch(IOException expected){check(!Files.exists(mirror.resolve(target)),"Safe overlap without acknowledgement leaves target absent");}client.action(restore.put("confirmLinkedRestore",true));check(Arrays.equals(old,Files.readAllBytes(mirror.resolve(target)))&&Arrays.equals(current,Files.readAllBytes(mirror.resolve(relative))),"acknowledged local alternate restore verified with current bytes unchanged");
        client.action(new JSONObject().put("action","closeLocalRecovery").put("recoveryId",safeGrant));client.action(new JSONObject().put("action","setAutoMode").put("profileId",profile).put("autoMode","off"));client.action(new JSONObject().put("action","removeProfile").put("id",profile));
        JSONObject retired=client.action(new JSONObject().put("action","startLocalRecovery"));String retiredGrant=retired.getString("id");check(!retired.optBoolean("linkedFolder")&&!retired.optBoolean("autoMayShare"),"retired link retained independent local recovery");String alternate="local-recovery-after-retire.txt";client.action(new JSONObject().put("action","restoreVersion").put("recoveryId",retiredGrant).put("path",relative).put("versionId",version).put("targetPath",alternate));check(Arrays.equals(old,Files.readAllBytes(mirror.resolve(alternate)))&&Arrays.equals(current,Files.readAllBytes(mirror.resolve(relative))),"actual retired-link local-only restored prior bytes");client.action(new JSONObject().put("action","closeLocalRecovery").put("recoveryId",retiredGrant));
    }

    interface Condition{boolean test(JSONObject state)throws Exception;}
    private static JSONObject waitFor(Client c,int seconds,Condition condition)throws Exception{
        long end=System.currentTimeMillis()+seconds*1000L;
        while(System.currentTimeMillis()<end){JSONObject s=c.state();if(condition.test(s))return s;Thread.sleep(1500);}
        throw new IOException("Timed out waiting for virtual test peer");
    }
    private static boolean trusted(JSONObject s,String id)throws Exception{
        JSONArray peers=s.optJSONArray("peers");if(peers==null)return false;
        for(int i=0;i<peers.length();i++)if(id.equals(peers.getJSONObject(i).getString("id"))&&peers.getJSONObject(i).optBoolean("trusted"))return true;
        return false;
    }
    private static boolean completed(JSONArray rows,String id)throws Exception{
        if(rows==null)return false;
        for(int i=0;i<rows.length();i++){JSONObject r=rows.getJSONObject(i);if(id.equals(r.optString("id")))return "completed".equals(r.optString("status"));}
        return false;
    }
    private static JSONObject matchingOffer(JSONObject s,String peer,String name,String hash)throws Exception{
        JSONArray offers=s.optJSONArray("offers");if(offers==null)return null;
        for(int i=0;i<offers.length();i++){
            JSONObject offer=offers.getJSONObject(i);
            if(!peer.equals(offer.optString("peerId"))||!"pending".equals(offer.optString("status")))continue;
            JSONArray files=offer.getJSONArray("files");if(files.length()!=1)continue;
            JSONObject f=files.getJSONObject(0);
            if(name.equals(f.optString("path"))&&hash.equals(f.optString("sha256")))return offer;
        }
        return null;
    }
    private static String sha(byte[] b)throws Exception{
        StringBuilder s=new StringBuilder();for(byte v:MessageDigest.getInstance("SHA-256").digest(b))s.append(String.format(Locale.ROOT,"%02x",v&255));return s.toString();
    }

    private static final class Client {
        final String origin,cookie;
        Client(String bootstrap)throws Exception {
            URI u=new URI(bootstrap);
            if(!"http".equals(u.getScheme())||!"127.0.0.1".equals(u.getHost())||u.getPort()<1)throw new IOException("unexpected local UI origin");
            origin="http://127.0.0.1:"+u.getPort();
            HttpURLConnection c=connect(bootstrap,"GET");
            try{
                if(c.getResponseCode()!=303)throw new IOException("bootstrap did not issue redirect");
                String header=c.getHeaderField("Set-Cookie");
                if(header==null||!header.contains("HttpOnly"))throw new IOException("missing local session cookie");
                cookie=header.split(";",2)[0];
            }finally{c.disconnect();}
        }
        private static HttpURLConnection connect(String url,String method)throws Exception{
            HttpURLConnection c=(HttpURLConnection)new URL(url).openConnection(java.net.Proxy.NO_PROXY);
            c.setConnectTimeout(15000);c.setReadTimeout(20000);c.setInstanceFollowRedirects(false);c.setRequestMethod(method);return c;
        }
        private HttpURLConnection request(String path,String method,byte[] body,boolean auth,String requestOrigin,String type)throws Exception{
            HttpURLConnection c=connect(origin+path,method);
            if(auth)c.setRequestProperty("Cookie",cookie);
            if(requestOrigin!=null)c.setRequestProperty("Origin",requestOrigin);
            if(body!=null){c.setDoOutput(true);c.setFixedLengthStreamingMode(body.length);c.setRequestProperty("Content-Type",type);try(OutputStream out=c.getOutputStream()){out.write(body);}}
            return c;
        }
        int raw(String path,String method,byte[] body,boolean auth,String requestOrigin)throws Exception{
            HttpURLConnection c=request(path,method,body,auth,requestOrigin,"application/json");
            try{return c.getResponseCode();}finally{c.disconnect();}
        }
        int rawBootstrap(String url)throws Exception{HttpURLConnection c=connect(url,"GET");try{return c.getResponseCode();}finally{c.disconnect();}}
        String response(HttpURLConnection c)throws Exception{
            try{
                int status=c.getResponseCode();
                if(status<200||status>=300)throw new IOException("Local test HTTP "+status);
                try(InputStream in=c.getInputStream();ByteArrayOutputStream out=new ByteArrayOutputStream()){
                    byte[] buf=new byte[8192];int n;
                    while((n=in.read(buf))>=0){out.write(buf,0,n);if(out.size()>4<<20)throw new IOException("test response limit");}
                    return new String(out.toByteArray(),StandardCharsets.UTF_8);
                }
            }finally{c.disconnect();}
        }
        String getText(String path)throws Exception{return response(request(path,"GET",null,true,null,"application/json"));}
        JSONObject state()throws Exception{return new JSONObject(getText("/api/state"));}
        JSONObject action(JSONObject value)throws Exception{return new JSONObject(response(request("/api/action","POST",value.toString().getBytes(StandardCharsets.UTF_8),true,origin,"application/json")));}
        JSONArray actionArray(JSONObject value)throws Exception{Object result=new JSONTokener(response(request("/api/action","POST",value.toString().getBytes(StandardCharsets.UTF_8),true,origin,"application/json"))).nextValue();if(result instanceof JSONArray)return (JSONArray)result;if(result instanceof JSONObject&&((JSONObject)result).optJSONArray("versions")!=null)return ((JSONObject)result).getJSONArray("versions");throw new IOException("Unexpected local test array response");}
        JSONObject stage(String name,byte[] bytes)throws Exception{
            String path="/api/stage?name="+URLEncoder.encode(name,"UTF-8")+"&size="+bytes.length+"&group=android-native-smoke";
            return new JSONObject(response(request(path,"POST",bytes,true,origin,"application/octet-stream")));
        }
    }
}
