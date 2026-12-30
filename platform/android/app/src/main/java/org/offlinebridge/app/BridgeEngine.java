package org.offlinebridge.app;

import android.content.Context;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import java.io.File;
import java.nio.file.Path;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import mobile.Mobile;

/**
 * Process-lifetime engine owner. No boot receiver, persistent service restart,
 * hidden wake lock, or automatic background-mode activation. Only the visible
 * Activity, an explicit picker/operation, or the visible foreground service
 * holds the engine open.
 */
final class BridgeEngine {
    interface Callback { void result(String url,long generation,Exception error); }
    static final Handler MAIN=new Handler(Looper.getMainLooper());
    private static final ExecutorService SERIAL=Executors.newSingleThreadExecutor(r -> {
        Thread t=new Thread(r,"offlinebridge-engine"); t.setDaemon(true); return t;
    });
    private static boolean keyReady;
    private static volatile boolean running;
    private static volatile Context ownerContext;
    private static final NativeNetwork NETWORK=new NativeNetwork();
    private static String lastAddresses="";
    private static final Runnable NETWORK_TICK=new Runnable(){
        @Override public void run(){
            Context context=ownerContext;
            if(context!=null && running){
                if(background){
                    android.app.NotificationManager nm=context.getSystemService(android.app.NotificationManager.class);
                    android.app.NotificationChannel ch=nm.getNotificationChannel("offlinebridge_transfers");
                    if(!nm.areNotificationsEnabled()||ch!=null&&ch.getImportance()==android.app.NotificationManager.IMPORTANCE_NONE){
                        context.stopService(new android.content.Intent(context,BridgeService.class));
                        setBackground(false);
                    }
                }
                SERIAL.execute(()->{if(running)refreshAddresses(context);});
                MAIN.postDelayed(this,4000);
            }
        }
    };
    private static long generation;
    private static WifiManager.MulticastLock multicast;
    private static volatile boolean background;
    private static volatile int visibleOwners;
    private static volatile int holds;
    private static final Runnable IDLE=()->{
        if (visibleOwners>0||background||holds>0) return;
        SERIAL.execute(()->{
            // Lease changes can occur before the serialized task starts.
            if (visibleOwners>0||background||holds>0) return;
            if (running) {
                try { Mobile.stop(); running=false; }
                catch (Exception ignored) { MAIN.post(BridgeEngine::schedule); return; }
            }
            releaseMulticast();
            Context context=ownerContext;
            if(context!=null)NETWORK.close(context);
            lastAddresses="";
            MAIN.post(()->MAIN.removeCallbacks(NETWORK_TICK));
        });
    };

    static Path stateDir(Context c) {
        return new File(c.getNoBackupFilesDir(),"OfflineBridge").toPath();
    }

    static void setVisible(boolean value) {
        // An explicit Android share can open a second Activity instance.
        // Closing one must not stop the still-visible owner's engine.
        if(value)visibleOwners++;else if(visibleOwners>0)visibleOwners--;
        schedule();
    }
    static void setBackground(boolean value) {
        background=value;
        schedule();
    }
    static boolean isBackground() { return background; }
    static void hold() { holds++; MAIN.removeCallbacks(IDLE); }
    static void release() { if (holds>0) holds--; schedule(); }
    private static void schedule() {
        MAIN.removeCallbacks(IDLE);
        if (visibleOwners==0&&!background&&holds==0) MAIN.postDelayed(IDLE,3000);
    }

    static void ensure(Context owner,Callback callback) {
        Context context=owner.getApplicationContext();
        ownerContext=context;
        SERIAL.execute(()->{
            String result=null;
            Exception error=null;
            String phase="Android identity";
            try {
                if (!keyReady) {
                    go.Seq.setContext(context);
                    Mobile.setSecretProtector(new NativeKeyProtector());
                    keyReady=true;
                }
                if (!running) {
                    String name="Android";
                    String model=Build.MODEL;
                    if (model!=null && !model.trim().isEmpty()) {
                        // Avoid device-unique identifiers; this is a hardware
                        // model, not the system user's personal device name.
                        String safe=model.replaceAll("[\\p{Cc}\\p{Cf}]","").trim();
                        if (safe.length()>60) safe=safe.substring(0,60);
                        if (!safe.isEmpty()) name="Android · "+safe;
                    }
                    phase="Local network";
                    String ips=NETWORK.refresh(context);
                    acquireMulticast(context);
                    try {
                        phase="Private Go engine";
                        result=Mobile.start(stateDir(context).toString(),name);
                        running=true; generation++;
                        Mobile.setNativeAddresses(ips);
                        lastAddresses=ips;
                    } catch (Exception e) {
                        releaseMulticast();NETWORK.close(context);
                        if(running){try{Mobile.stop();}catch(Exception ignored){}running=false;}
                        throw e;
                    }
                } else {
                    phase="Local UI session";
                    refreshAddresses(context);
                    result=Mobile.url();
                }
            } catch (Exception e) {
                error=e; android.util.Log.w("OfflineBridge","Startup blocked at "+phase+" · "+classify(e));
            } catch (LinkageError e) {
                error=new IllegalStateException("The native engine is not available for this device.",e);
                android.util.Log.w("OfflineBridge","Native binding unavailable");
            }
            final String url=result; final long gen=generation; final Exception problem=error;
            MAIN.post(()->callback.result(url,gen,problem));
            // If startup finished after all owners left, ensure a stop wake.
            MAIN.post(()->{
                schedule();
                MAIN.removeCallbacks(NETWORK_TICK);
                if(running) MAIN.postDelayed(NETWORK_TICK,4000);
            });
        });
    }

    // Fixed diagnostic labels: never log raw exception messages (which may
    // contain local paths, content URIs, device names or session tokens).
    private static String classify(Exception error){
        String msg=error.getMessage()==null?"":error.getMessage().toLowerCase(java.util.Locale.ROOT);
        if(msg.contains("permission denied")||msg.contains("access denied")||error instanceof SecurityException)return "platform permission";
        if(msg.contains("keystore")||msg.contains("protect identity")||msg.contains("identity key"))return "identity protection";
        if(msg.contains("address already")||msg.contains("bind")||msg.contains("socket"))return "network listener";
        if(msg.contains("symlink")||msg.contains("directory")||msg.contains("root")||msg.contains("state"))return "private storage";
        return "operation failed ("+error.getClass().getSimpleName()+")";
    }
    private static void refreshAddresses(Context context){
        try {
            String ips=NETWORK.refresh(context);
            if (!ips.equals(lastAddresses)) {
                Mobile.setNativeAddresses(ips);
                lastAddresses=ips;
            }
        } catch(Exception ignored) {}
    }
    private static void acquireMulticast(Context context) {
        try {
            WifiManager wifi=context.getSystemService(WifiManager.class);
            if (wifi!=null) {
                multicast=wifi.createMulticastLock("OfflineBridge discovery");
                multicast.setReferenceCounted(false);
                multicast.acquire();
            }
        } catch (RuntimeException ignored) { multicast=null; }
    }
    private static void releaseMulticast() {
        try { if (multicast!=null&&multicast.isHeld()) multicast.release(); }
        catch (RuntimeException ignored) {}
        multicast=null;
    }
}
