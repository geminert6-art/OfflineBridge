package org.offlinebridge.app;

import android.app.*;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.IBinder;

/** Visible, opt-in data-sync foreground service; starts only from the app
 * while foreground. START_NOT_STICKY deliberately does not revive it. */
public final class BridgeService extends Service {
    static final String ENABLE="org.offlinebridge.app.BACKGROUND_ENABLE";
    static final String DISABLE="org.offlinebridge.app.BACKGROUND_DISABLE";
    private static final String CHANNEL="offlinebridge_transfers";
    private static final int NOTIFICATION=102;

    @Override public IBinder onBind(Intent intent) { return null; }

    @Override public int onStartCommand(Intent intent,int flags,int startId) {
        if (intent==null || !ENABLE.equals(intent.getAction())) {
            disable(); return START_NOT_STICKY;
        }
        try {
            NotificationManager manager=getSystemService(NotificationManager.class);
            NotificationChannel channel=new NotificationChannel(CHANNEL,
                    getString(R.string.background_channel),NotificationManager.IMPORTANCE_LOW);
            channel.setDescription(getString(R.string.background_channel_description));
            manager.createNotificationChannel(channel);
            Intent open=new Intent(this,MainActivity.class);
            open.addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP|Intent.FLAG_ACTIVITY_CLEAR_TOP);
            PendingIntent launch=PendingIntent.getActivity(this,0,open,PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
            Intent stop=new Intent(this,BridgeService.class).setAction(DISABLE);
            PendingIntent action=PendingIntent.getService(this,1,stop,PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
            Notification note=new Notification.Builder(this,CHANNEL)
                    .setSmallIcon(R.drawable.ic_notification)
                    .setContentTitle(getString(R.string.background_notification_title))
                    .setContentText(getString(R.string.background_notification_text))
                    .setContentIntent(launch)
                    .setOnlyAlertOnce(true)
                    .setOngoing(true)
                    .setCategory(Notification.CATEGORY_SERVICE)
                    .setVisibility(Notification.VISIBILITY_PRIVATE)
                    .addAction(new Notification.Action.Builder(null,getString(R.string.background_stop),action).build())
                    .build();
            if (Build.VERSION.SDK_INT>=29) startForeground(NOTIFICATION,note,ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
            else startForeground(NOTIFICATION,note);
            BridgeEngine.setBackground(true);
            BridgeEngine.ensure(this,(url,generation,error)->{ if(error!=null) disable(); });
        } catch (RuntimeException failure) { disable(); }
        return START_NOT_STICKY;
    }

    private void disable() {
        BridgeEngine.setBackground(false);
        stopForeground(STOP_FOREGROUND_REMOVE);
        stopSelf();
    }
    @Override public void onDestroy() {
        BridgeEngine.setBackground(false);
        super.onDestroy();
    }
    @Override public void onTaskRemoved(Intent rootIntent) {
        // Dismissing the task also dismisses the foreground transfer mode.
        disable();
        super.onTaskRemoved(rootIntent);
    }
    @Override public void onTimeout(int startId,int fgsType) { disable(); }
}
