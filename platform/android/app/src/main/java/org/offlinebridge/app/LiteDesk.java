package org.offlinebridge.app;

import android.app.AlertDialog;
import android.content.*;
import android.content.res.Configuration;
import android.database.Cursor;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.content.res.ColorStateList;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.provider.OpenableColumns;
import android.text.InputFilter;
import android.view.*;
import android.widget.*;
import org.json.*;

import java.io.*;
import java.nio.file.*;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicReference;

/**
 * Native-first Android workspace for local transfers and reviewed folder links.
 * It calls exactly the same authenticated loopback API as the full workspace.
 * Every peer trust, selected-file send and incoming accept remains explicit.
 */
final class LiteDesk {
    private static final int MAX_DRAFT=512, MAX_REVIEW=256, MAX_VISIBLE_ACTIVITY=100;
    private final MainActivity host;
    private final LinearLayout root, tabs, body;
    private final ScrollView scroll;
    private final TextView status;
    private final Handler main=new Handler(Looper.getMainLooper());
    private final ExecutorService serial=Executors.newSingleThreadExecutor(r->{
        Thread t=new Thread(r,"offlinebridge-lite");t.setDaemon(true);return t;
    });
    private final int bg,panel,fg,muted,accent,line,accentText;
    private final List<Draft> draft=new ArrayList<>();
    private final List<String> ambiguousStages=new ArrayList<>();
    private LiteClient client;
    private JSONObject state;
    private String renderedKey="";
    private String page="devices",selectedPeer="";
    private String recoveryId="",recoveryFolder="",recoveryExpiry="",historyQuery="",historyAfter="",versionPath="";
    private JSONObject historyPage;private JSONArray versionRows;private int versionOffset;
    private boolean recoveryLinked,recoveryAutoMayShare;
    private final Deque<String> historyBack=new ArrayDeque<>();
    private long sessionGeneration=-1;
    private boolean active=true,busy,polling,destroyed;
    private AtomicBoolean stageCancelled,qrCancelled;
    private String pendingQr,pendingError;
    private Uri[] queuedShare;
    private String working="";
    private AlertDialog dialog;
    private String linkedDialogProfile="";
    private Runnable cancelLinkedDialog;

    private static final class Draft {
        final Uri uri;final String name;final long size;final boolean shared;
        Draft(Uri uri,String name,long size,boolean shared){this.uri=uri;this.name=name;this.size=size;this.shared=shared;}
    }
    LiteDesk(MainActivity host){
        this.host=host;
        boolean night=(host.getResources().getConfiguration().uiMode&Configuration.UI_MODE_NIGHT_MASK)==Configuration.UI_MODE_NIGHT_YES;
        bg=color(night?"#13231F":"#F5F3EE");panel=color(night?"#1D3932":"#FFFFFF");
        fg=color(night?"#F1F6EF":"#1D3932");muted=color(night?"#B4C7BE":"#63736D");
        accent=color(night?"#D9F1B1":"#1D3932");accentText=color(night?"#1D3932":"#FFFFFF");
        line=color(night?"#35554B":"#DCE4DB");
        root=new LinearLayout(host);root.setOrientation(LinearLayout.VERTICAL);root.setBackgroundColor(bg);
        LinearLayout header=new LinearLayout(host);header.setBaselineAligned(false);header.setGravity(Gravity.CENTER_VERTICAL);header.setPadding(dp(14),dp(12),dp(10),dp(4));
        ImageView mark=new ImageView(host);mark.setImageResource(R.drawable.ic_launcher);mark.setContentDescription("OfflineBridge");
        header.addView(mark,new LinearLayout.LayoutParams(dp(44),dp(44)));
        LinearLayout titles=column();titles.setPadding(dp(10),0,0,0);
        titles.addView(label("OfflineBridge",18,fg,true));titles.addView(label("Native transfer mode",12,muted,false));
        header.addView(titles,new LinearLayout.LayoutParams(0,-2,1));
        Button settings=button("Settings",()->select("settings"),false);settings.setTextSize(12);settings.setMinWidth(0);settings.setPadding(dp(4),0,dp(4),0);header.addView(settings,new LinearLayout.LayoutParams(dp(76),dp(48)));
        root.addView(header,new LinearLayout.LayoutParams(-1,-2));
        status=label("Connecting to your local workspace…",12,muted,false);status.setPadding(dp(16),dp(6),dp(16),dp(10));
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        root.addView(status,new LinearLayout.LayoutParams(-1,-2));
        tabs=new LinearLayout(host);tabs.setBaselineAligned(false);tabs.setGravity(Gravity.CENTER_VERTICAL);tabs.setPadding(dp(8),0,dp(8),dp(4));root.addView(tabs,new LinearLayout.LayoutParams(-1,-2));
        scroll=new ScrollView(host);scroll.setFillViewport(true);scroll.setClipToPadding(false);
        body=column();body.setPadding(dp(14),dp(8),dp(14),dp(20));scroll.addView(body,new ScrollView.LayoutParams(-1,-2));
        root.addView(scroll,new LinearLayout.LayoutParams(-1,0,1));
        render();
    }
    View view(){return root;}
    void reflow(){render();}
    private int color(String s){return Color.parseColor(s);}
    private int dp(float n){return(int)(n*host.getResources().getDisplayMetrics().density+0.5f);}
    private LinearLayout column(){LinearLayout v=new LinearLayout(host);v.setOrientation(LinearLayout.VERTICAL);return v;}
    private TextView label(String value,int size,int color,boolean bold){
        TextView t=new TextView(host);t.setText(value);t.setTextColor(color);t.setTextSize(size);
        t.setTypeface(Typeface.create("sans-serif",bold?Typeface.BOLD:Typeface.NORMAL));t.setLineSpacing(dp(2),1f);return t;
    }
    private GradientDrawable background(int fill,int radius,boolean border){
        GradientDrawable d=new GradientDrawable();d.setColor(fill);d.setCornerRadius(dp(radius));if(border)d.setStroke(dp(1),line);return d;
    }
    private Button button(String text,Runnable run,boolean primary){
        Button b=new Button(host);b.setText(text);b.setAllCaps(false);b.setTextSize(14);b.setTextColor(primary?accentText:fg);
        b.setMinHeight(dp(48));b.setPadding(dp(10),dp(6),dp(10),dp(6));
        b.setBackground(new RippleDrawable(ColorStateList.valueOf(color(primary?"#33FFFFFF":"#221D3932")),background(primary?accent:panel,12,!primary),null));
        b.setStateListAnimator(null);b.setElevation(dp(primary?1:0));enabled(b,!busy);b.setOnClickListener(v->run.run());return b;
    }
    private static void enabled(Button b,boolean on){b.setEnabled(on);b.setAlpha(on?1f:0.55f);}
    private void addButton(LinearLayout parent,String text,Runnable click,boolean primary){
        Button b=button(text,click,primary);LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(-1,-2);p.topMargin=dp(9);parent.addView(b,p);
    }
    private void text(LinearLayout parent,String value,int size,int color,boolean bold){
        TextView t=label(value,size,color,bold);LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(-1,-2);p.topMargin=dp(5);parent.addView(t,p);
    }
    private LinearLayout card(){
        LinearLayout c=column();c.setPadding(dp(14),dp(12),dp(14),dp(14));c.setBackground(background(panel,15,true));
        LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(-1,-2);p.bottomMargin=dp(12);body.addView(c,p);return c;
    }
    private void heading(String title,String description){
        TextView h=label(title,24,fg,true);body.addView(h,new LinearLayout.LayoutParams(-1,-2));
        TextView d=label(description,14,muted,false);LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(-1,-2);p.bottomMargin=dp(14);p.topMargin=dp(3);body.addView(d,p);
    }
    private static JSONObject obj(Object... args){
        JSONObject j=new JSONObject();try{for(int i=0;i<args.length;i+=2)j.put(String.valueOf(args[i]),args[i+1]);}catch(JSONException e){throw new IllegalArgumentException(e);}return j;
    }
    private static JSONArray array(JSONObject o,String key){JSONArray a=o==null?null:o.optJSONArray(key);return a==null?new JSONArray():a;}
    private JSONObject self(){JSONObject s=state==null?null:state.optJSONObject("self");return s==null?new JSONObject():s;}
    private JSONArray peers(){return array(state,"peers");}
    private static String shortID(String id){return id==null||id.length()<12?id:id.substring(0,6)+"…"+id.substring(id.length()-6);}
    private static String fingerprint(String id){
        if(id==null)return "Unavailable";StringBuilder b=new StringBuilder();for(int i=0;i<id.length();i+=8){if(i>0)b.append(' ');b.append(id,i,Math.min(id.length(),i+8));}return b.toString();
    }
    private static String localTime(String value){try{return java.time.format.DateTimeFormatter.ofPattern("MMM d, h:mm a",Locale.getDefault()).withZone(java.time.ZoneId.systemDefault()).format(java.time.Instant.parse(value));}catch(Exception e){return value;}}
    private String peerName(String id){
        JSONArray p=peers();for(int i=0;i<p.length();i++){JSONObject q=p.optJSONObject(i);if(q!=null&&id.equals(q.optString("id")))return q.optString("name",shortID(id));}return shortID(id);
    }
    private static boolean trusted(JSONObject snapshot,String id){if(id==null||id.isEmpty())return false;JSONArray p=array(snapshot,"peers");for(int i=0;i<p.length();i++){JSONObject q=p.optJSONObject(i);if(q!=null&&id.equals(q.optString("id"))&&q.optBoolean("trusted",false))return true;}return false;}
    private boolean trusted(String id){return trusted(state,id);}
    private static boolean activeProfile(JSONObject snapshot,String id){if(id==null||id.isEmpty())return false;JSONArray profiles=array(snapshot,"profiles");for(int i=0;i<profiles.length();i++){JSONObject p=profiles.optJSONObject(i);if(p!=null&&id.equals(p.optString("id")))return p.optBoolean("enabled",false)&&trusted(snapshot,p.optString("peerId"));}return false;}
    private boolean activeProfile(String id){return activeProfile(state,id);}
    private boolean requireProfile(String id){if(activeProfile(id))return true;toast("Folder link is inactive. Local recovery remains available.");return false;}
    private void dismissLinkedReview(){if(linkedDialogProfile.isEmpty())return;Runnable cancel=cancelLinkedDialog;AlertDialog current=dialog;linkedDialogProfile="";cancelLinkedDialog=null;if(cancel!=null)cancel.run();if(current!=null)current.dismiss();}
    private void applyState(JSONObject snapshot){state=snapshot;if(!linkedDialogProfile.isEmpty()&&!activeProfile(linkedDialogProfile)){dismissLinkedReview();toast("Folder permission changed. The linked review was closed; local recovery remains available.");}}
    private boolean canReviewOffer(JSONObject offer){String profileID=offer.optString("profileId","");return trusted(offer.optString("peerId"))&&!offer.optBoolean("orphan")&&!offer.optBoolean("discarded")&&(profileID.isEmpty()&&offer.optString("profile","").isEmpty()||activeProfile(profileID));}
    private static long total(JSONArray files){long n=0;for(int i=0;i<files.length();i++){JSONObject f=files.optJSONObject(i);if(f!=null){long v=Math.max(0,f.optLong("size"));if(n>Long.MAX_VALUE-v)return Long.MAX_VALUE;n+=v;}}return n;}
    private static int count(JSONObject row){return row.optInt("fileCount",array(row,"files").length());}
    private static long rowTotal(JSONObject row){return row.optLong("totalBytes",total(array(row,"files")));}
    private static String bytes(long size){
        if(size<0)return "size checked on send";
        if(size<1024)return size+" B";
        String[] units={"KiB","MiB","GiB","TiB"};double n=size/1024d;int i=0;while(n>=1024&&i<units.length-1){n/=1024;i++;}
        return String.format(Locale.ROOT,n>=100?"%.0f %s":"%.1f %s",n,units[i]);
    }

    void connect(String url,long generation){
        if(destroyed)return;
        if(client!=null&&sessionGeneration==generation){resume();return;}
        if(sessionGeneration!=generation){dismissLinkedReview();clearRecoveryState();}sessionGeneration=generation;
        busy=true;working="Opening local workspace…";updateStatus();render();
        BridgeEngine.hold();
        serial.execute(()->{
            LiteClient next=null;JSONObject snapshot=null;Exception error=null;
            try{next=new LiteClient(url);snapshot=next.state();}catch(Exception e){error=e;}
            LiteClient c=next;JSONObject s=snapshot;Exception failure=error;
            main.post(()->{
                BridgeEngine.release();
                if(destroyed||sessionGeneration!=generation)return;
                busy=false;working="";
                if(failure==null){client=c;applyState(s);renderedKey="";}
                else{client=null;toast(LiteClient.safeMessage(failure.getMessage()));}
                render();schedulePoll();if(failure==null){host.liteSessionReady();flushSharedSelection();}
            });
        });
    }
    void resume(){if(destroyed)return;active=true;schedulePoll();if(pendingError!=null){String message=pendingError;pendingError=null;showActionError(message);}else if(pendingQr!=null){String value=pendingQr;pendingQr=null;reviewInvitation(value);}else flushSharedSelection();}
    void pause(){active=false;main.removeCallbacks(tick);dismissLinkedReview();}
    void destroy(){
        releaseRecoveryQuietly();
        destroyed=true;active=false;main.removeCallbacks(tick);
        if(stageCancelled!=null)stageCancelled.set(true);
        if(qrCancelled!=null)qrCancelled.set(true);pendingQr=null;pendingError=null;queuedShare=null;
        dismissLinkedReview();if(dialog!=null)try{dialog.dismiss();}catch(Exception ignored){}
        serial.shutdown();
    }
    boolean back(){if(!"devices".equals(page)){select("recovery".equals(page)?"folders":"devices");return true;}return false;}
    private void select(String next){if("recovery".equals(page)&&!"recovery".equals(next))releaseRecoveryQuietly();page=next;scroll.scrollTo(0,0);render();}
    private void schedulePoll(){
        main.removeCallbacks(tick);if(!active||destroyed)return;
        JSONArray jobs=array(state,"transfers"),offers=array(state,"offers");boolean live=false;
        for(JSONArray rows:new JSONArray[]{jobs,offers})for(int i=0;i<rows.length();i++){JSONObject row=rows.optJSONObject(i);if(row!=null&&!terminal(row.optString("status"))){live=true;break;}}
        long delay=jobs.length()+offers.length()>500?6000:live?2000:4000;
        main.postDelayed(tick,delay);
    }
    private final Runnable tick=new Runnable(){
        @Override public void run(){
            if(!active||destroyed)return;
            if(client!=null&&!busy&&!polling){
                polling=true;LiteClient c=client;
                serial.execute(()->{
                    JSONObject s=null;Exception e=null;try{s=c.state();}catch(Exception error){e=error;}
                    JSONObject snapshot=s;Exception failure=e;
                    main.post(()->{
                        polling=false;if(destroyed||c!=client)return;
                        if(failure==null){String key=stateKey(snapshot);applyState(snapshot);if(!key.equals(renderedKey)){renderedKey=key;render();}else updateStatus();}
                        else{client=null;dismissLinkedReview();render();}
                    });
                });
            }
            schedulePoll();
        }
    };
    private String stateKey(JSONObject snapshot){
        // Compact state summaries; do not rebuild cards on timestamp-only
        // discovery pings or thousands of irrelevant older filenames.
        StringBuilder key=new StringBuilder();
        key.append(snapshot.optJSONObject("self")).append(snapshot.optJSONObject("settings")).append(BridgeEngine.isBackground());
        JSONArray peers=array(snapshot,"peers");
        for(int i=0;i<peers.length();i++){JSONObject p=peers.optJSONObject(i);if(p!=null)key.append(p.optString("id")).append(p.optString("name")).append(p.optString("address")).append(p.optBoolean("online")).append(p.optBoolean("trusted"));}
        key.append(array(snapshot,"pairRequests")).append(array(snapshot,"profiles")).append(snapshot.optJSONObject("auto"));
        for(String kind:new String[]{"offers","transfers"}){
            JSONArray rows=array(snapshot,kind);
            for(int i=0;i<rows.length();i++){
                JSONObject row=rows.optJSONObject(i);if(row==null)continue;
                if(i>=MAX_VISIBLE_ACTIVITY&&terminal(row.optString("status"))&&!row.optBoolean("syncReview"))continue;
                key.append(row.optString("id")).append(row.optString("status")).append(row.optLong("doneBytes")).append(row.optLong("totalBytes")).append(row.optBoolean("syncReview")).append(row.optString("profileId")).append(row.optBoolean("orphan")).append(row.optBoolean("discarded")).append(row.optString("error"));
            }
        }
        return key.toString();
    }
    private void updateStatus(){
        if(busy)status.setText(working.isEmpty()?"Working safely…":working);
        else if(client==null)status.setText("Local session unavailable · retry");
        else status.setText("Local workspace ready · "+(BridgeEngine.isBackground()?"background on":"foreground transfers"));
    }
    private void render(){
        if(destroyed)return;
        updateStatus();tabs.removeAllViews();
        Configuration config=host.getResources().getConfiguration();boolean stacked=config.screenWidthDp<255||(config.fontScale>=1.4f&&config.screenWidthDp<420);
        tabs.setOrientation(stacked?LinearLayout.VERTICAL:LinearLayout.HORIZONTAL);LinearLayout row=tabs;int index=0;
        for(String[] tab:new String[][]{{"devices","Devices"},{"send","Send"},{"inbox","Inbox"},{"activity","Activity"}}){
            if(stacked&&index%2==0){row=new LinearLayout(host);row.setBaselineAligned(false);row.setGravity(Gravity.CENTER_VERTICAL);tabs.addView(row,new LinearLayout.LayoutParams(-1,-2));}
            final String key=tab[0];Button b=button(tab[1],()->select(key),page.equals(key));b.setTextSize(11.5f);b.setMinWidth(0);b.setMinimumWidth(0);
            b.setSingleLine(true);b.setEllipsize(android.text.TextUtils.TruncateAt.END);b.setPadding(dp(2),0,dp(2),0);b.setGravity(Gravity.CENTER);enabled(b,true);
            b.setContentDescription(tab[1]);b.setSelected(page.equals(key));LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(0,dp(Math.max(48,32*config.fontScale)),1);p.setMargins(dp(3),dp(stacked?2:0),dp(3),dp(stacked?2:0));row.addView(b,p);index++;
        }
        int previous=scroll.getScrollY();body.removeAllViews();
        if(qrCancelled!=null){LinearLayout pending=card();text(pending,"Reading selected QR image",17,fg,true);text(pending,"Image decoding stays on this Android device.",13,muted,false);Button stop=button("Cancel QR read",()->{if(qrCancelled!=null)qrCancelled.set(true);working="Canceling QR read…";updateStatus();},false);enabled(stop,true);pending.addView(stop,new LinearLayout.LayoutParams(-1,dp(48)));}
        if(client==null){
            heading("Local workspace","The native client uses the same authenticated engine as the full app.");
            LinearLayout c=card();text(c,busy?"Connecting…":"Connection paused",18,fg,true);
            text(c,busy?"Your private workspace is opening.":"Reopen the local session. Previously staged or approved transfers remain in app storage.",14,muted,false);
            addButton(c,"Retry connection",host::reconnectLite,true);addButton(c,"Try full workspace",host::openFullWorkspace,false);
        }else{
            switch(page){
                case "send":renderSend();break;
                case "inbox":renderInbox();break;
                case "activity":renderActivity();break;
                case "settings":renderSettings();break;
                case "folders":renderFolders();break;
                case "recovery":renderRecovery();break;
                default:renderDevices();
            }
        }
        scroll.post(()->scroll.scrollTo(0,previous));
    }

    private void renderDevices(){
        heading("Your devices","Pair with a device on the same Wi-Fi or hotspot.");
        LinearLayout own=card();text(own,self().optString("name","This Android device"),19,fg,true);
        String address=self().optString("address","");
        text(own,address.startsWith("127.")||address.isEmpty()?"No LAN address · connect to Wi-Fi/hotspot":address,13,muted,false);
        addButton(own,"Show my fingerprint",()->showIdentity(),false);
        Configuration config=host.getResources().getConfiguration();
        if(config.screenWidthDp>=260&&config.fontScale<=1.15f){LinearLayout actions=new LinearLayout(host);actions.setBaselineAligned(false);Button invite=button("Invite device",this::invite,true),join=button("Use invitation",this::join,false);invite.setContentDescription("Create one-time invitation");join.setContentDescription("Use an invitation, QR or text");LinearLayout.LayoutParams first=new LinearLayout.LayoutParams(0,-2,1),second=new LinearLayout.LayoutParams(0,-2,1);first.rightMargin=dp(5);second.leftMargin=dp(5);actions.addView(invite,first);actions.addView(join,second);LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(-1,-2);p.topMargin=dp(9);own.addView(actions,p);}
        else{addButton(own,"Create one-time invitation",this::invite,true);addButton(own,"Use an invitation",this::join,false);}
        JSONArray requests=array(state,"pairRequests");
        for(int i=0;i<requests.length();i++){
            JSONObject r=requests.optJSONObject(i);if(r==null)continue;
            LinearLayout c=card();text(c,r.optString("name","Device"),17,fg,true);text(c,r.optString("direction")+" · "+r.optString("status"),13,muted,false);
            if("incoming".equals(r.optString("direction"))&&"pending".equals(r.optString("status"))){
                addButton(c,"Review fingerprint",()->reviewPair(r),true);
            }else addButton(c,"Dismiss request",()->simple("rejectPair",obj("id",r.optString("id")),"Request dismissed"),false);
        }
        JSONArray devices=peers();
        if(devices.length()==0){LinearLayout c=card();text(c,"No trusted devices yet",17,fg,true);text(c,"Compare fingerprints before trusting a device. Pairing does not automatically send files.",14,muted,false);}
        for(int i=0;i<devices.length();i++){
            JSONObject p=devices.optJSONObject(i);if(p==null)continue;
            LinearLayout c=card();text(c,p.optString("name",shortID(p.optString("id"))),17,fg,true);
            text(c,(p.optBoolean("online")?"Recently reachable":"Not recently seen")+" · "+shortID(p.optString("id")),13,muted,false);
            addButton(c,"Manage trusted device",()->managePeer(p),false);
        }
    }
    private void showIdentity(){
        show(new AlertDialog.Builder(host).setTitle("This device's fingerprint")
                .setMessage(fingerprint(self().optString("id"))+"\n\nCompare this exact value on the other device.")
                .setPositiveButton("Done",null).create());
    }
    private void invite(){
        perform("Creating invitation…",c->c.action(obj("action","createInvite")),r->{
            String invite=r.optString("text","");if(invite.isEmpty()){toast("No invitation returned.");return;}
            LinearLayout content=column();content.setPadding(dp(18),dp(8),dp(18),dp(8));
            String qr=r.optString("qr","");
            if(qr.startsWith("data:image/png;base64,")&&qr.length()<512000){
                try{
                    byte[] encoded=android.util.Base64.decode(qr.substring(qr.indexOf(',')+1),android.util.Base64.DEFAULT);
                    BitmapFactory.Options options=new BitmapFactory.Options();options.inJustDecodeBounds=true;
                    BitmapFactory.decodeByteArray(encoded,0,encoded.length,options);
                    if(options.outWidth>0&&options.outWidth<=1024&&options.outHeight>0&&options.outHeight<=1024){
                        options.inJustDecodeBounds=false;Bitmap bitmap=BitmapFactory.decodeByteArray(encoded,0,encoded.length,options);
                        ImageView image=new ImageView(host);image.setImageBitmap(bitmap);image.setContentDescription("One-time pairing QR code");image.setBackgroundColor(Color.WHITE);
                        LinearLayout.LayoutParams p=new LinearLayout.LayoutParams(dp(180),dp(180));p.gravity=Gravity.CENTER_HORIZONTAL;content.addView(image,p);
                    }
                }catch(RuntimeException ignored){}
            }
            text(content,"Expires in about two minutes. Read this QR image or take a QR photo on the other device, or copy and paste the invitation.",14,muted,false);
            TextView payload=label(invite,12,fg,false);payload.setTextIsSelectable(true);payload.setMaxLines(6);content.addView(payload,new LinearLayout.LayoutParams(-1,-2));
            show(new AlertDialog.Builder(host).setTitle("Invite a device").setView(content)
                    .setNegativeButton("Close",null)
                    .setNeutralButton("Cancel invitation",(d,w)->simple("cancelInvite",obj(),"Invitation canceled"))
                    .setPositiveButton("Copy",(d,w)->{
                        ClipboardManager clipboard=(ClipboardManager)host.getSystemService(Context.CLIPBOARD_SERVICE);
                        clipboard.setPrimaryClip(ClipData.newPlainText("One-use OfflineBridge invitation",invite));toast("One-use invitation copied.");
                    }).create());
        });
    }
    private void join(){
        EditText field=new EditText(host);field.setHint("Paste entire invitation");field.setMinLines(4);field.setMaxLines(7);field.setInputType(android.text.InputType.TYPE_CLASS_TEXT|android.text.InputType.TYPE_TEXT_FLAG_MULTI_LINE|android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        field.setFilters(new InputFilter[]{new InputFilter.LengthFilter(4096)});
        LinearLayout box=column();box.setPadding(dp(20),dp(6),dp(20),dp(6));text(box,"Use a current QR or text invitation from the other device. Images are decoded entirely on this device; nothing is sent before review.",14,muted,false);box.addView(field,new LinearLayout.LayoutParams(-1,-2));
        Button image=button("Read QR image…",()->{if(dialog!=null)dialog.dismiss();host.pickLiteQR(false);},false);box.addView(image,new LinearLayout.LayoutParams(-1,dp(48)));
        if(host.liteCanCapture()){Button photo=button("Take QR photo…",()->{if(dialog!=null)dialog.dismiss();host.pickLiteQR(true);},false);box.addView(photo,new LinearLayout.LayoutParams(-1,dp(48)));}
        ScrollView scroll=new ScrollView(host);scroll.addView(box);AlertDialog d=new AlertDialog.Builder(host).setTitle("Use invitation").setView(scroll).setNegativeButton("Cancel",null).setPositiveButton("Review invitation",null).create();show(d);
        d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{String value=field.getText().toString().trim();try{NativeQrDecoder.reviewPayload(value);}catch(Exception e){field.setError(e.getMessage());return;}d.dismiss();reviewInvitation(value);});
    }
    private void reviewInvitation(String payload){
        if(destroyed)return;if(!active){pendingQr=payload;return;}final JSONObject validated;
        try{validated=NativeQrDecoder.reviewPayload(payload);}catch(Exception e){toast(e.getMessage());return;}JSONObject device=validated.optJSONObject("device");
        LinearLayout box=column();box.setPadding(dp(20),dp(6),dp(20),dp(8));text(box,device.optString("name","Device"),18,fg,true);text(box,"Fingerprint",13,muted,true);text(box,fingerprint(device.optString("id")),15,fg,false);text(box,"Local address · "+validated.optString("address"),14,muted,false);text(box,"Expires · "+localTime(validated.optString("expiresAt")),12,muted,false);text(box,"Compare the exact fingerprint with the other device. This will send a pairing request only after you approve below.",14,muted,false);
        CheckBox checked=new CheckBox(host);checked.setText("I checked the exact fingerprint");box.addView(checked,new LinearLayout.LayoutParams(-1,-2));ScrollView scroll=new ScrollView(host);scroll.addView(box);
        AlertDialog d=new AlertDialog.Builder(host).setTitle("Review invitation").setView(scroll).setNegativeButton("Cancel",null).setPositiveButton("Request pairing",(x,w)->{if(checked.isChecked())perform("Requesting pairing…",c->c.action(obj("action","pair","invitation",validated)),r->toast("Wait for the inviting device to approve your fingerprint."));}).create();show(d);d.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(false);checked.setOnCheckedChangeListener((v,b)->d.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(b));
    }
    void receiveQr(Uri image,File ownedCapture){
        if(destroyed||busy||image==null){if(ownedCapture!=null)ownedCapture.delete();return;}if(ownedCapture==null&&!host.canReadDocument(image)){toast("The selected image did not grant document access.");return;}
        busy=true;working="Reading QR image locally…";qrCancelled=new AtomicBoolean();AtomicBoolean cancel=qrCancelled;render();BridgeEngine.hold();
        serial.execute(()->{String payload=null,error=null;try{payload=NativeQrDecoder.decode(host,image,cancel);}catch(Exception e){error=e.getMessage()==null?"QR image could not be decoded.":e.getMessage();}finally{if(ownedCapture!=null)ownedCapture.delete();}
            final String result=payload,failure=error;main.post(()->{BridgeEngine.release();if(destroyed)return;qrCancelled=null;busy=false;working="";render();if(result!=null&&!cancel.get())reviewInvitation(result);else if(!cancel.get())toast(failure==null?"No QR invitation found.":failure);});});
    }
    private void reviewPair(JSONObject r){
        LinearLayout box=column();box.setPadding(dp(20),dp(6),dp(20),dp(8));
        text(box,r.optString("name","Unverified device"),17,fg,true);text(box,fingerprint(r.optString("id")),15,fg,false);
        text(box,"Compare this fingerprint with the one on the other device. A familiar device name is not proof.",14,muted,false);
        CheckBox verify=new CheckBox(host);verify.setText("I checked the exact fingerprint");box.addView(verify,new LinearLayout.LayoutParams(-1,-2));
        AlertDialog d=new AlertDialog.Builder(host).setTitle("Trust this device?").setView(box).setNeutralButton("Decline",(x,w)->simple("rejectPair",obj("id",r.optString("id")),"Pairing declined")).setNegativeButton("Cancel",null).setPositiveButton("Trust",(x,w)->{if(verify.isChecked())simple("approvePair",obj("id",r.optString("id")),"Device trusted");}).create();
        show(d);d.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(false);verify.setOnCheckedChangeListener((v,checked)->d.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(checked));
    }
    private void managePeer(JSONObject p){
        String id=p.optString("id");
        show(new AlertDialog.Builder(host).setTitle(p.optString("name","Trusted device"))
                .setMessage(fingerprint(id)+"\n\nAddress: "+p.optString("address","Unavailable"))
                .setNegativeButton("Done",null)
                .setNeutralButton("Update address",(d,w)->{
                    EditText field=new EditText(host);field.setHint("192.168.1.10:12345");field.setSingleLine(true);
                    show(new AlertDialog.Builder(host).setTitle("Verify a new local address").setView(field).setNegativeButton("Cancel",null).setPositiveButton("Verify",(x,j)->simple("updateAddress",obj("peerId",id,"address",field.getText().toString().trim()),"Paired device address verified")).create());
                }).setPositiveButton("Revoke trust",(d,w)->confirm("Revoke this device?","This device will no longer be trusted. You can pair again later.","Revoke",()->simple("revoke",obj("peerId",id),"Trust revoked"))).create());
    }

    private void renderSend(){
        heading("Send files","Only files you select are prepared. The receiver must accept your offer.");
        LinearLayout c=card();text(c,draft.size()+" selected "+(draft.size()==1?"file":"files"),18,fg,true);
        addButton(c,"Choose documents…",host::pickLiteFiles,true);
        if(!draft.isEmpty()){
            long size=0;boolean unknown=false;for(Draft d:draft){if(d.size<0)unknown=true;else if(size<=Long.MAX_VALUE-d.size)size+=d.size;}
            text(c,bytes(size)+(unknown?" + unknown sizes":""),13,muted,false);
            for(Draft d:new ArrayList<>(draft.subList(0,Math.min(20,draft.size())))){
                LinearLayout row=new LinearLayout(host);row.setGravity(Gravity.CENTER_VERTICAL);row.setPadding(0,dp(4),0,0);
                LinearLayout copy=column();copy.addView(label(OfferReview.label(d.name),14,fg,true));copy.addView(label(bytes(d.size),12,muted,false));
                row.addView(copy,new LinearLayout.LayoutParams(0,-2,1));
                Button remove=button("Remove",()->{draft.remove(d);render();},false);remove.setTextSize(12);row.addView(remove,new LinearLayout.LayoutParams(-2,dp(44)));
                c.addView(row,new LinearLayout.LayoutParams(-1,-2));
            }
            if(draft.stream().anyMatch(d->OfferReview.hasSpacing(d.name)))text(c,OfferReview.SPACING_LEGEND,12,muted,false);
            if(draft.size()>20){text(c,"+"+(draft.size()-20)+" more selected",13,muted,false);addButton(c,"View all selected names",()->showDraftNames(false),false);}
            addButton(c,"Clear selection",()->{draft.clear();render();},false);
        }
        LinearLayout target=card();text(target,"Recipient",17,fg,true);
        JSONArray ps=peers();List<String> ids=new ArrayList<>(),names=new ArrayList<>();
        for(int i=0;i<ps.length();i++){JSONObject p=ps.optJSONObject(i);if(p!=null&&p.optBoolean("trusted",true)){ids.add(p.optString("id"));names.add(p.optString("name",shortID(p.optString("id")))+" · "+shortID(p.optString("id"))+(p.optBoolean("online")?" · Online":" · Offline"));}}
        if(!ids.contains(selectedPeer))selectedPeer="";
        // Independent native list survives discovery refresh; Spinner popup did not.
        Button choose=button(selectedPeer.isEmpty()?"Choose a trusted device…":peerName(selectedPeer)+" · Change device",()->{AlertDialog options=new AlertDialog.Builder(host).setTitle("Choose a trusted device").setSingleChoiceItems(names.toArray(new String[0]),ids.indexOf(selectedPeer),(d,index)->{String id=ids.get(index);d.dismiss();if(trusted(id)){selectedPeer=id;render();}else toast("That device is no longer trusted.");}).setNegativeButton("Cancel",null).create();show(options);},false);
        enabled(choose,!busy&&!ids.isEmpty());target.addView(choose,new LinearLayout.LayoutParams(-1,-2));Button send=button("Send selected files",this::confirmSend,true);enabled(send,!busy&&!draft.isEmpty()&&!selectedPeer.isEmpty());target.addView(send,new LinearLayout.LayoutParams(-1,-2));
        if(ids.isEmpty())text(target,"Pair a device first.",13,muted,false);
        if(stageCancelled!=null){Button cancel=button("Stop preparing files",()->{stageCancelled.set(true);working="Stopping safely…";updateStatus();},false);enabled(cancel,true);target.addView(cancel,new LinearLayout.LayoutParams(-1,dp(48)));}
        if(!ambiguousStages.isEmpty()){
            LinearLayout warning=card();text(warning,"Prepared files retained",17,fg,true);
            text(warning,"A previous Send request was interrupted. Check Activity before repeating it. You can discard its remaining unreferenced private staging files.",14,muted,false);
            addButton(warning,"Check Activity",()->select("activity"),false);
            addButton(warning,"Discard retained staging",()->confirm("Discard prepared files?","This removes only unreferenced private staging copies from the interrupted request. It does not delete the source documents or cancel a queued offer.","Discard",this::clearAmbiguous),false);
        }
    }
    boolean canReviewShare(){return !destroyed&&!busy&&dialog==null&&queuedShare==null;}
    void queueSharedSelection(Uri[] selected){if(destroyed||selected==null||selected.length==0||queuedShare!=null)return;queuedShare=selected.clone();flushSharedSelection();}
    private void flushSharedSelection(){if(destroyed||!active||busy||client==null||queuedShare==null||dialog!=null)return;Uri[] selected=queuedShare;queuedShare=null;receiveSelection(selected,true);}
    void receiveSelection(Uri[] selected){receiveSelection(selected,false);}
    private void receiveSelection(Uri[] selected,boolean shared){
        if(selected==null||selected.length==0||destroyed)return;
        if(busy){toast("Finish the current action first.");return;}
        busy=true;working="Reading selected document names…";render();BridgeEngine.hold();
        serial.execute(()->{
            List<Draft> additions=new ArrayList<>();int failed=0;
            for(Uri uri:selected){
                try{
                    if(!(shared?host.canReadSharedDocument(uri):host.canReadDocument(uri)))throw new IOException("Document permission unavailable.");
                    String name=null;long size=-1;
                    try(Cursor cursor=host.getContentResolver().query(uri,new String[]{OpenableColumns.DISPLAY_NAME,OpenableColumns.SIZE},null,null,null)){
                        if(cursor!=null&&cursor.moveToFirst()){name=cursor.getString(0);if(!cursor.isNull(1))size=cursor.getLong(1);}
                    }
                    SafeFiles.checkedComponent(name);
                    if(size>SafeFiles.MAX_FILE_SIZE)throw new IOException("Selected file is too large.");
                    additions.add(new Draft(uri,name,size<0?-1:size,shared));
                }catch(Exception e){failed++;}
            }
            final int invalid=failed;
            main.post(()->{BridgeEngine.release();if(destroyed)return;busy=false;working="";
                Set<String> names=new HashSet<>();for(Draft d:draft)names.add(SafeFiles.fold(d.name));int skipped=invalid,added=0;
                for(Draft d:additions){if(draft.size()>=MAX_DRAFT||!names.add(SafeFiles.fold(d.name))){skipped++;continue;}draft.add(d);added++;}
                select("send");toast(added+" selected"+(skipped>0?" · "+skipped+" invalid, duplicate or excess files skipped":"")+".");
            });
        });
    }
    private void confirmSend(){
        if(busy||draft.isEmpty()||!trusted(selectedPeer)){toast("Choose files and a trusted device first.");return;}
        if(draft.size()>20){showDraftNames(true);return;}
        StringBuilder text=new StringBuilder("Offer "+draft.size()+" selected file"+(draft.size()==1?"":"s")+" to "+peerName(selectedPeer)+" ("+shortID(selectedPeer)+")?\n\n");
        for(Draft d:draft)text.append(OfferReview.label(d.name)).append(" · ").append(bytes(d.size)).append("\n");
        if(draft.stream().anyMatch(d->OfferReview.hasSpacing(d.name)))text.append("\n").append(OfferReview.SPACING_LEGEND).append("\n");
        text.append("\nThe files are staged privately, then the receiver can accept or decline.");
        confirm("Send to "+peerName(selectedPeer)+"?",text.toString(),"Send",this::sendDraft);
    }
    private void showDraftNames(boolean authorize){
        if(busy||draft.isEmpty()||!active)return;final List<Draft> reviewed=new ArrayList<>(draft);final String recipient=selectedPeer;
        LinearLayout box=column();box.setPadding(dp(18),dp(6),dp(18),dp(8));text(box,reviewed.size()+" selected files"+(authorize?" to "+peerName(recipient)+" · "+shortID(recipient):""),17,fg,true);
        if(reviewed.stream().anyMatch(d->OfferReview.hasSpacing(d.name)))text(box,OfferReview.SPACING_LEGEND,12,muted,false);
        StringBuilder all=new StringBuilder();for(int i=0;i<reviewed.size();i++){Draft file=reviewed.get(i);all.append(i+1).append(". ").append(OfferReview.label(file.name)).append(" · ").append(bytes(file.size)).append("\n\n");}
        ScrollView scroll=new ScrollView(host);TextView names=label(all.toString(),14,fg,false);scroll.addView(names,new ScrollView.LayoutParams(-1,-2));box.addView(scroll,new LinearLayout.LayoutParams(-1,dp(Math.max(100,Math.min(320,host.getResources().getConfiguration().screenHeightDp/2)))));
        CheckBox ack=new CheckBox(host);if(authorize){ack.setText("I reviewed these exact selections and approve sending to this trusted recipient");ack.setEnabled(false);box.addView(ack,new LinearLayout.LayoutParams(-1,-2));}
        AlertDialog d=new AlertDialog.Builder(host).setTitle(authorize?"Review all selected files":"All selected names").setView(box).setNegativeButton("Cancel",null).setPositiveButton(authorize?"Send reviewed files":"Done",null).create();show(d);Button send=d.getButton(AlertDialog.BUTTON_POSITIVE);if(!authorize)return;send.setEnabled(false);final boolean[] viewed={false};
        Runnable check=()->{if(!d.isShowing())return;if(scroll.getHeight()>0&&names.getHeight()>0&&!scroll.canScrollVertically(1))viewed[0]=true;ack.setEnabled(viewed[0]);send.setEnabled(viewed[0]&&ack.isChecked());};scroll.setOnScrollChangeListener((v,x,y,ox,oy)->check.run());scroll.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->check.run());ack.setOnCheckedChangeListener((v,b)->check.run());scroll.post(check);
        send.setOnClickListener(v->{if(!viewed[0]||!ack.isChecked())return;if(!reviewed.equals(draft)||!recipient.equals(selectedPeer)||!trusted(recipient)){d.dismiss();toast("Selection or recipient changed. Review again.");return;}d.dismiss();sendDraft();});
    }
    private InputStream selectedStream(Draft file)throws IOException{
        if(!(file.shared?host.canReadSharedDocument(file.uri):host.canReadDocument(file.uri)))throw new IOException("A selected document's temporary permission expired. Choose it again.");
        InputStream in=host.getContentResolver().openInputStream(file.uri);if(in==null)throw new IOException("A selected file is unavailable.");return in;
    }
    private JSONObject stage(LiteClient c,Draft file,String group,AtomicBoolean cancel)throws Exception{
        if(file.size>=0){try(InputStream in=selectedStream(file)){return c.stage(file.name,file.size,group,in,cancel);}}
        // Unknown-length providers are streamed to a bounded private temp
        // file so the local API receives an exact Content-Length.
        Path dir=BridgeEngine.stateDir(host).resolve("LiteStaging");
        Files.createDirectories(dir);if(Files.isSymbolicLink(dir))throw new IOException("Private staging unavailable.");
        Path temp=Files.createTempFile(dir,".offlinebridge-lite-",".part");
        try{
            long cap=Math.max(0,dir.toFile().getUsableSpace()-(32L<<20));
            if(cap==0)throw new IOException("Not enough private storage.");
            SafeFiles.Digest digest;
            try(InputStream in=selectedStream(file);FileOutputStream out=new FileOutputStream(temp.toFile(),false)){
                OutputStream bounded=new OutputStream(){long used;private void fit(int n)throws IOException{if(used>cap-n)throw new IOException("Not enough private storage.");used+=n;}
                    @Override public void write(int n)throws IOException{fit(1);out.write(n);}
                    @Override public void write(byte[] b,int o,int n)throws IOException{fit(n);out.write(b,o,n);}
                    @Override public void flush()throws IOException{out.flush();}};
                digest=SafeFiles.copy(in,bounded,-1,cancel);out.getFD().sync();
            }
            try(InputStream in=SafeFiles.openRegular(temp)){return c.stage(file.name,digest.size,group,in,cancel);}
        }finally{try{Files.deleteIfExists(temp);}catch(IOException ignored){}}
    }
    private void sendDraft(){
        if(busy||client==null||!trusted(selectedPeer)||draft.isEmpty())return;
        final List<Draft> selection=new ArrayList<>(draft);final String target=selectedPeer;final LiteClient c=client;
        AtomicBoolean cancel=new AtomicBoolean();stageCancelled=cancel;busy=true;working="Preparing selected files…";render();BridgeEngine.hold();
        serial.execute(()->{
            List<String> staged=new ArrayList<>();boolean sent=false,attempted=false;String failure=null;JSONObject snapshot=null;
            try{
                String group=UUID.randomUUID().toString();
                for(int i=0;i<selection.size();i++){
                    SafeFiles.checkCancel(cancel);Draft file=selection.get(i);String note="Preparing "+(i+1)+" of "+selection.size()+" · "+file.name;
                    main.post(()->{if(!destroyed){working=note;updateStatus();}});
                    staged.add(stage(c,file,group,cancel).getString("id"));
                }
                SafeFiles.checkCancel(cancel);attempted=true;
                main.post(()->{if(!destroyed){working="Offering verified files…";stageCancelled=null;render();}});
                c.action(obj("action","send","peerId",target,"files",new JSONArray(staged)));
                sent=true;
            }catch(Exception e){
                failure=cancel.get()&&!attempted?"Preparation canceled. Source documents were not changed.":LiteClient.safeMessage(e.getMessage());
                if(!attempted)for(String id:staged)c.discard(id);
            }
            try{snapshot=c.state();}catch(Exception ignored){}
            final boolean success=sent,uncertain=attempted&&!sent;
            final String error=failure;final JSONObject next=snapshot;
            main.post(()->{
                BridgeEngine.release();if(destroyed)return;busy=false;stageCancelled=null;working="";
                if(next!=null)applyState(next);
                if(success){draft.clear();select("activity");toast("Offer sent. The receiver must accept it.");}
                else{if(uncertain){ambiguousStages.addAll(staged);draft.clear();toast("Send result uncertain. Check Activity before repeating.");}else toast(error);render();}
            });
        });
    }
    private void clearAmbiguous(){
        if(client==null||busy)return;List<String> ids=new ArrayList<>(ambiguousStages);
        perform("Discarding unused prepared copies…",c->{for(String id:ids)c.discard(id);return obj("ok",true);},r->{ambiguousStages.clear();render();toast("Unused preparation cleanup requested.");});
    }

    private void renderInbox(){
        heading("Inbox","Review incoming offers before saving any files.");
        JSONArray offers=array(state,"offers");boolean pending=false;
        for(int i=0;i<offers.length();i++){
            JSONObject o=offers.optJSONObject(i);if(o==null||!"pending".equals(o.optString("status")))continue;pending=true;
            LinearLayout c=card();text(c,peerName(o.optString("peerId"))+" wants to send files",17,fg,true);
            JSONArray files=array(o,"files");text(c,count(o)+" files · "+bytes(rowTotal(o))+(o.optString("profile","").isEmpty()?"":" · linked folder"),13,muted,false);
            if(canReviewOffer(o))addButton(c,"Review offer",()->reviewOffer(o),true);else{text(c,"The sender or folder permission is inactive. Nothing can be accepted from this offer.",13,muted,true);addButton(c,"Decline offer",()->simple("reject",obj("id",o.optString("id")),"Offer declined"),false);}
        }
        if(!pending){LinearLayout c=card();text(c,"Nothing awaiting approval",17,fg,true);text(c,"New offers appear here. No file is saved before you approve its offer.",14,muted,false);}
        LinearLayout save=card();text(save,"Save received files",17,fg,true);text(save,"Completed Inbox files are private until you choose a destination. Existing documents are never overwritten.",14,muted,false);
        addButton(save,"Save to local folder…",()->host.runLiteNative("exportInbox"),true);
    }
    private void reviewOffer(JSONObject o){
        if(!"pending".equals(o.optString("status"))||!canReviewOffer(o)){toast("This offer is no longer waiting or its permission is inactive.");return;}
        if(count(o)<1||count(o)>OfferReview.MAX_FILES){showActionError("The complete incoming manifest is outside the supported 512-file offer limit. Nothing was accepted.");return;}
        final String id=o.optString("id"),peer=o.optString("peerId"),profile=o.optString("profile",""),profileId=o.optString("profileId","");final int expected=count(o);final long expectedTotal=rowTotal(o);
        final AtomicReference<OfferReview.Snapshot> reviewed=new AtomicReference<>();
        perform("Loading the complete incoming manifest…",c->{JSONObject detail=c.action(obj("action","transferDetails","id",id,"direction","incoming"));OfferReview.Snapshot snap=offerSnapshot(detail);snap.checkSummary(id,peer,profile,profileId,expected,expectedTotal);reviewed.set(snap);return detail;},r->{if(reviewed.get()!=null)showOfferPage(new OfferReview.Session(reviewed.get()),0);});
    }
    private static String jsonText(JSONObject value,String key,boolean optional)throws IOException{
        Object v=value.opt(key);if(v==null||v==JSONObject.NULL){if(optional)return "";throw new IOException("Missing reviewed field: "+key);}
        if(!(v instanceof String))throw new IOException("Invalid reviewed field: "+key);return (String)v;
    }
    private static long jsonLong(JSONObject value,String key)throws IOException{
        Object v=value.opt(key);if(!(v instanceof Number))throw new IOException("Invalid reviewed byte or count field.");Number n=(Number)v;long exact=n.longValue();if(n.doubleValue()!=exact)throw new IOException("Non-integer reviewed byte or count field.");return exact;
    }
    private static boolean jsonBoolean(JSONObject value,String key,boolean optional)throws IOException{
        Object v=value.opt(key);if(v==null||v==JSONObject.NULL){if(optional)return false;throw new IOException("Missing reviewed flag: "+key);}
        if(!(v instanceof Boolean))throw new IOException("Invalid reviewed flag: "+key);return (Boolean)v;
    }
    private static OfferReview.Entry fileEntry(JSONObject file)throws IOException{
        if(file==null)throw new IOException("Missing exact file identity.");return new OfferReview.Entry(jsonText(file,"path",false),jsonLong(file,"size"),jsonText(file,"sha256",false));
    }
    private static OfferReview.Entry optionalEntry(JSONObject row,String key)throws IOException{
        if(!row.has(key)||row.isNull(key))return null;JSONObject value=row.optJSONObject(key);if(value==null)throw new IOException("Invalid current file identity.");return fileEntry(value);
    }
    private OfferReview.Snapshot offerSnapshot(JSONObject detail)throws Exception{return offerSnapshot(detail,false);}
    private OfferReview.Snapshot offerSnapshot(JSONObject detail,boolean completed)throws Exception{
        JSONArray files=detail.optJSONArray("files");if(files==null)throw new IOException("The complete incoming manifest is unavailable.");
        long declaredCount=jsonLong(detail,"fileCount");if(declaredCount<1||declaredCount>OfferReview.MAX_FILES||files.length()!=declaredCount)throw new IOException("The complete incoming manifest count does not match.");int count=(int)declaredCount;
        List<OfferReview.Entry> entries=new ArrayList<>(count);for(int i=0;i<count;i++)entries.add(fileEntry(files.getJSONObject(i)));
        String id=jsonText(detail,"id",false),peer=jsonText(detail,"peerId",false),profile=jsonText(detail,"profile",true),profileId=jsonText(detail,"profileId",true),status=jsonText(detail,"status",false);boolean truncated=jsonBoolean(detail,"manifestTruncated",false);long total=jsonLong(detail,"totalBytes");
        if(jsonBoolean(detail,"orphan",true)||jsonBoolean(detail,"discarded",true))throw new IOException("The linked offer has no active permission. Nothing was approved.");
        if(completed){if(!jsonBoolean(detail,"syncReview",true)||jsonBoolean(detail,"applied",true))throw new IOException("The completed receipt no longer awaits linked review.");return OfferReview.completedReceipt(id,peer,profile,profileId,status,truncated,count,total,entries);}
        return OfferReview.complete(id,peer,profile,profileId,status,truncated,count,total,entries);
    }
    private void showOfferPage(OfferReview.Session review,int pageIndex){
        if(destroyed||!active){review.cancel();return;}
        if(!trusted(review.snapshot.peerId)||review.snapshot.linked()&&!requireProfile(review.snapshot.profileId)){review.cancel();return;}
        if(!review.canOpen(pageIndex)){review.cancel();toast("Review every manifest page before accepting.");return;}
        OfferReview.Snapshot manifest=review.snapshot;boolean last=pageIndex==review.pages()-1;
        LinearLayout box=column();box.setPadding(dp(18),dp(6),dp(18),dp(8));
        text(box,"From "+peerName(manifest.peerId)+" · "+shortID(manifest.peerId),16,fg,true);
        if(pageIndex==0)text(box,"Device fingerprint · "+fingerprint(manifest.peerId),12,muted,false);
        text(box,manifest.count+" files · "+bytes(manifest.total)+" · page "+(pageIndex+1)+" of "+review.pages(),14,fg,true);
        if(manifest.linked())text(box,"Linked folder: "+OfferReview.label(manifest.profile)+". Acceptance stages verified bytes for a separate apply review.",12,muted,false);
        else text(box,"Acceptance saves verified bytes privately to Inbox.",12,muted,false);
        if(manifest.page(pageIndex).stream().anyMatch(f->OfferReview.hasSpacing(f.path)))text(box,OfferReview.SPACING_LEGEND,12,muted,false);
        ScrollView scroll=new ScrollView(host);LinearLayout entries=column();entries.setPadding(0,dp(4),0,dp(8));scroll.addView(entries,new ScrollView.LayoutParams(-1,-2));
        int number=pageIndex*OfferReview.PAGE_SIZE+1;
        for(OfferReview.Entry file:manifest.page(pageIndex)){
            TextView path=label(number++ +". "+OfferReview.label(file.path),14,fg,true);entries.addView(path,new LinearLayout.LayoutParams(-1,-2));
            TextView meta=label(bytes(file.size)+" ("+file.size+" bytes) · SHA-256",12,muted,false);entries.addView(meta,new LinearLayout.LayoutParams(-1,-2));
            TextView digest=label(fingerprint(file.sha256),11,muted,false);digest.setTypeface(Typeface.MONOSPACE);digest.setContentDescription("Exact SHA-256 "+file.sha256);
            LinearLayout.LayoutParams row=new LinearLayout.LayoutParams(-1,-2);row.bottomMargin=dp(11);entries.addView(digest,row);
        }
        int screen=host.getResources().getConfiguration().screenHeightDp;
        box.addView(scroll,new LinearLayout.LayoutParams(-1,dp(Math.max(96,Math.min(300,screen/3)))));
        TextView progress=label("Scroll through this page before continuing.",12,muted,false);box.addView(progress,new LinearLayout.LayoutParams(-1,-2));
        CheckBox ack=new CheckBox(host);if(last){ack.setText("I reviewed every page and approve this exact offer");ack.setEnabled(false);box.addView(ack,new LinearLayout.LayoutParams(-1,-2));}
        AlertDialog.Builder builder=new AlertDialog.Builder(host).setTitle("Review incoming files").setView(box).setNegativeButton("Cancel",(d,w)->review.cancel()).setPositiveButton(last?"Accept reviewed offer":"Next page",null).setOnCancelListener(d->review.cancel());
        if(pageIndex>0)builder.setNeutralButton("Previous",(d,w)->showOfferPage(review,pageIndex-1));else builder.setNeutralButton("Decline",(d,w)->{review.cancel();simple("reject",obj("id",manifest.id),"Offer declined");});
        AlertDialog d=builder.create();if(manifest.linked()){if(!showLinked(d,manifest.profileId,review::cancel))return;}else show(d);Button next=d.getButton(AlertDialog.BUTTON_POSITIVE);next.setEnabled(false);
        Runnable validate=()->{if(!d.isShowing())return;
            // A zero-height unlaid-out scroll is NOT a visible review page.
            if(scroll.getHeight()>0&&entries.getHeight()>0&&!scroll.canScrollVertically(1))review.markVisible(pageIndex);
            boolean seen=review.viewed(pageIndex);progress.setText(seen?"Page reviewed · "+(pageIndex+1)+" / "+review.pages():"Scroll through this page before continuing.");
            if(last)ack.setEnabled(review.complete());next.setEnabled(last?review.canApprove(pageIndex,ack.isChecked()):seen);
        };
        scroll.setOnScrollChangeListener((v,x,y,ox,oy)->validate.run());scroll.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->validate.run());ack.setOnCheckedChangeListener((v,b)->validate.run());scroll.post(validate);
        next.setOnClickListener(v->{
            if(last){if(!review.approve(pageIndex,ack.isChecked()))return;d.dismiss();perform("Verifying the reviewed manifest…",c->{OfferReview.Snapshot fresh=offerSnapshot(c.action(obj("action","transferDetails","id",manifest.id,"direction","incoming")));JSONObject freshState=c.state();if(!trusted(freshState,manifest.peerId)||manifest.linked()&&!activeProfile(freshState,manifest.profileId)||!review.permitsFresh(fresh))throw new IOException("The exact incoming offer changed or its permission expired after review. Open it again; no data was accepted.");return c.action(obj("action","accept","id",manifest.id));},r->toast("Reviewed offer accepted"));}
            else{if(!review.viewed(pageIndex))return;d.dismiss();showOfferPage(review,pageIndex+1);}
        });
    }

    private static boolean terminal(String status){return "completed".equals(status)||"cancelled".equals(status)||"rejected".equals(status);}
    private void renderActivity(){
        heading("Activity","Track verified progress and recover interrupted offers.");
        JSONArray outgoing=array(state,"transfers"),incoming=array(state,"offers");
        if(outgoing.length()==0&&incoming.length()==0){LinearLayout c=card();text(c,"No transfers yet",17,fg,true);text(c,"Your sends and approved incoming files appear here.",14,muted,false);}
        for(int i=0;i<Math.min(outgoing.length(),MAX_VISIBLE_ACTIVITY);i++){JSONObject t=outgoing.optJSONObject(i);if(t!=null)transfer(t,true);}
        for(int i=0;i<Math.min(incoming.length(),MAX_VISIBLE_ACTIVITY);i++){JSONObject t=incoming.optJSONObject(i);if(t!=null)transfer(t,false);}
        if(outgoing.length()>MAX_VISIBLE_ACTIVITY||incoming.length()>MAX_VISIBLE_ACTIVITY){
            LinearLayout c=card();text(c,"More activity available",17,fg,true);text(c,"Recent activity is shown here. Use the full workspace for older history and search.",14,muted,false);addButton(c,"Open full workspace",host::openFullWorkspace,false);
        }
    }
    private void transfer(JSONObject t,boolean outbound){
        String id=t.optString("id"),state=t.optString("status","unknown");JSONArray files=array(t,"files");long size=rowTotal(t),done=0;
        JSONObject progress=t.optJSONObject("progress");
        if(progress!=null)for(int i=0;i<files.length();i++){JSONObject f=files.optJSONObject(i);if(f!=null){JSONObject p=progress.optJSONObject(f.optString("path"));if(p!=null)done+=Math.min(Math.max(0,p.optLong("offset")),Math.max(0,f.optLong("size")));}}
        done=t.optLong("doneBytes",done);
        if("completed".equals(state))done=size;
        LinearLayout c=card();text(c,(outbound?"To ":"From ")+peerName(t.optString("peerId")),17,fg,true);
        text(c,state+" · "+count(t)+" files",13,muted,false);text(c,bytes(done)+" / "+bytes(size),13,muted,false);
        ProgressBar bar=new ProgressBar(host,null,android.R.attr.progressBarStyleHorizontal);bar.setMax(1000);
        bar.setProgress(size==0?("completed".equals(state)?1000:0):(int)Math.min(1000,(double)done/size*1000));
        bar.setContentDescription("Transfer progress "+bar.getProgress()/10+" percent");c.addView(bar,new LinearLayout.LayoutParams(-1,dp(12)));
        String error=t.optString("error","");if(!error.isEmpty())text(c,LiteClient.safeMessage(error),13,muted,false);
        if(!outbound&&"pending".equals(state)&&canReviewOffer(t))addButton(c,"Review incoming offer",()->reviewOffer(t),true);
        if(outbound&&("paused".equals(state)||"failed".equals(state)||"error".equals(state)||"reconnecting".equals(state)))addButton(c,"Retry transfer",()->simple("retry",obj("id",id),"Retry requested"),true);
        if(!terminal(state)&&!"pending".equals(state))addButton(c,"Cancel transfer",()->confirm("Cancel this transfer?","The source files remain unchanged. Already completed copies may remain.","Cancel transfer",()->simple("cancel",obj("id",id),"Transfer canceled")),false);
        if(!outbound&&"completed".equals(state)&&t.optString("profile","").isEmpty()&&t.optString("profileId","").isEmpty()&&!t.optBoolean("orphan")&&!t.optBoolean("discarded"))addButton(c,"Save received files…",()->host.runLiteNative("exportInbox"),false);
        else if(!outbound&&t.optBoolean("syncReview")&&activeProfile(t.optString("profileId")))addButton(c,"Review linked-folder update",()->reviewIncoming(t),true);
    }

    private void renderFolders(){
        heading("Folder links","Compare the Android private mirror with an explicitly trusted peer.");
        JSONObject access=host.liteSafStatus();
        LinearLayout mirror=card();text(mirror,"Selected Android folder",17,fg,true);
        text(mirror,access.optBoolean("granted")?"Original folder authorized":"Choose or re-authorize a local folder before importing.",14,muted,false);
        addButton(mirror,"Choose / re-authorize folder…",()->host.runLiteNative("chooseSyncFolder"),false);
        if(access.optBoolean("granted")){
            addButton(mirror,"Refresh private mirror",()->host.runLiteNative("importSyncFolder"),false);
            addButton(mirror,"Save verified mirror copies",()->host.runLiteNative("exportSyncFolder"),false);
        }
        if(access.optBoolean("historyAvailable"))addButton(mirror,"Save previous mirror versions…",()->host.runLiteNative("exportMirrorHistory"),false);
        LinearLayout recovery=card();text(recovery,"Local-only version recovery",17,fg,true);text(recovery,"Browse retained peer-sync versions in the private mirror, even after a link was disconnected. Recovery itself does not reconnect or send anything to a peer.",14,muted,false);addButton(recovery,"Recover a retained version…",()->select("recovery"),false);
        JSONArray profiles=array(state,"profiles");
        if(profiles.length()==0){
            LinearLayout c=card();text(c,"No folder link",17,fg,true);
            text(c,"Create one matching link on each paired device. On Android the grant covers only the private mirror, never your whole phone.",14,muted,false);
            if(access.optBoolean("granted")&&peers().length()>0)addButton(c,"Create folder link",this::newProfile,true);
        }
        for(int i=0;i<profiles.length();i++){
            JSONObject p=profiles.optJSONObject(i);if(p==null)continue;
            LinearLayout c=card();text(c,p.optString("name","Folder link"),18,fg,true);
            text(c,peerName(p.optString("peerId"))+" · Android private mirror",13,muted,false);
            String profileId=p.optString("id");JSONArray excluded=array(p,"exclusions");
            text(c,excluded.length()==0?"Scope · all portable files in this private mirror":"Scope · "+excluded.length()+" matching network exclusions",13,muted,false);
            if(excluded.length()>0){StringBuilder policy=new StringBuilder();for(int j=0;j<Math.min(4,excluded.length());j++){if(j>0)policy.append(", ");policy.append(OfferReview.label(excluded.optString(j)));}if(excluded.length()>4)policy.append(" +").append(excluded.length()-4).append(" more");text(c,policy.toString(),13,muted,false);text(c,"Local import/save may copy the whole selected tree privately; excluded paths never enter this linked peer sync.",12,muted,false);}
            addButton(c,"View folder scope",()->folderScope(p),false);
            if(activeProfile(profileId)){
                addButton(c,"Preview changes",()->previewFolder(p),true);
                String mode=p.optString("autoMode","off");text(c,"Folder policy · "+autoModeLabel(mode),14,fg,true);
                JSONObject statuses=state.optJSONObject("auto"),status=statuses==null?null:statuses.optJSONObject(profileId);
                if(status!=null&&!"off".equals(mode)){text(c,status.optString("state","idle")+" · "+LiteClient.safeMessage(status.optString("message","Waiting for next check")),13,muted,false);String verified=status.optString("lastVerified","");if(!verified.isEmpty()&&!verified.startsWith("0001-"))text(c,"Last full verification · "+localTime(verified),12,muted,false);String next=status.optString("nextCheck","");if(!next.isEmpty()&&!next.startsWith("0001-"))text(c,"Next scheduled check · "+localTime(next),12,muted,false);if(status.optInt("manual")>0)text(c,status.optInt("manual")+" changes need manual review",13,muted,true);}
                addButton(c,"Change folder policy…",()->autoPolicy(p),false);
                if(!"off".equals(mode)){
                    addButton(c,"Check now",()->{if(requireProfile(profileId))simple("checkAuto",obj("profileId",profileId),"Full check queued. This card reports actual status.");},false);
                    addButton(c,"Turn background sync off",()->{if(requireProfile(profileId))simple("setAutoMode",obj("profileId",profileId,"autoMode","off"),"Background sync disabled");},false);
                }
            }else text(c,"Inactive link · no peer comparison or synchronization permission. Remove this retained link before reconnecting; local files and recovery remain available.",14,muted,true);
            addButton(c,"Remove folder link",()->confirm("Remove this link?","The peer's folder-link permission is removed. Existing private mirror files and retained copies are not deleted.","Remove",()->simple("removeProfile",obj("id",p.optString("id")),"Folder link removed")),false);
        }
        JSONArray offers=array(state,"offers");
        for(int i=0;i<offers.length();i++){
            JSONObject o=offers.optJSONObject(i);if(o==null||!o.optBoolean("syncReview")||!activeProfile(o.optString("profileId")))continue;
            LinearLayout c=card();text(c,"Folder update awaiting review",17,fg,true);text(c,peerName(o.optString("peerId"))+" · "+o.optString("profile"),13,muted,false);
            addButton(c,"Review update",()->reviewIncoming(o),true);
        }
        LinearLayout full=card();text(full,"Advanced review",17,fg,true);text(full,"Native mode reviews every staged incoming file, including safe conflict choices. Use the full workspace for folder comparisons over "+MAX_REVIEW+" entries, archive review, or repairing and forgetting retained versions.",14,muted,false);addButton(full,"Open full workspace",host::openFullWorkspace,false);
    }
    private void folderScope(JSONObject profile){
        JSONArray excluded=array(profile,"exclusions");StringBuilder scope=new StringBuilder("Link: "+OfferReview.label(profile.optString("name"))+"\nDevice: "+peerName(profile.optString("peerId"))+"\nPrivate Android mirror only. External import and Save remain separate, explicit actions.\n\n"+(activeProfile(profile.optString("id"))?"Link enabled.":"Inactive link. No sync permission."));
        if(excluded.length()==0)scope.append("\n\nNo network exclusions.");else{scope.append("\n\nExact excluded relative paths/subtrees (never transmitted in this link):\n");for(int i=0;i<excluded.length();i++)scope.append("\n").append(OfferReview.label(excluded.optString(i)));scope.append("\n\n").append(OfferReview.SPACING_LEGEND);}
        show(new AlertDialog.Builder(host).setTitle("Folder link scope").setMessage(scope.toString()).setPositiveButton("Done",null).create());
    }
    private static String autoModeLabel(String mode){return "safe".equals(mode)?"Apply safe changes":"review".equals(mode)?"Review only":"Manual only";}
    private void autoPolicy(JSONObject profile){
        final String id=profile.optString("id"),current=profile.optString("autoMode","off");if(!requireProfile(id))return;LinearLayout box=column();box.setPadding(dp(20),dp(6),dp(20),dp(8));text(box,"For "+profile.optString("name","this folder link")+" · "+peerName(profile.optString("peerId")),15,fg,true);
        RadioGroup group=new RadioGroup(host);group.setOrientation(RadioGroup.VERTICAL);Map<Integer,String> modes=new HashMap<>();final RadioButton[] safe={null};
        for(String mode:new String[]{"off","review","safe"}){RadioButton choice=new RadioButton(host);choice.setId(View.generateViewId());modes.put(choice.getId(),mode);String description="off".equals(mode)?"Compare and apply only when you choose.":"review".equals(mode)?"Both peers must permit automatic comparisons before file lists are shared. No automatic file transfers.":"Both peers opt in to verified additions and replacements only when the destination still matches the shared baseline.";choice.setText(autoModeLabel(mode)+"\n"+description);choice.setPadding(0,dp(4),0,dp(10));group.addView(choice,new RadioGroup.LayoutParams(-1,-2));if("safe".equals(mode)){safe[0]=choice;choice.setEnabled(!profile.optString("remoteGrantId","").isEmpty());}if(mode.equals(current))group.check(choice.getId());}
        box.addView(group,new LinearLayout.LayoutParams(-1,-2));if(profile.optString("remoteGrantId","").isEmpty())text(box,"Preview matching links once before safe automatic changes can be enabled.",13,muted,false);
        text(box,"Safe mode is standing permission for this link only. Previous bytes are retained. Conflicts and deletions always need review. Automatic batches are bounded to 128 files / 512 MiB. Only included paths in the private Android mirror can sync. External import/save remain explicit. Keep OfflineBridge open or enable its visible notification.",13,muted,false);
        CheckBox approval=new CheckBox(host);approval.setText("Allow safe additions/replacements without separate approval for each eligible transfer on this link");box.addView(approval,new LinearLayout.LayoutParams(-1,-2));ScrollView scroll=new ScrollView(host);scroll.addView(box);
        AlertDialog d=new AlertDialog.Builder(host).setTitle("Folder sync policy").setView(scroll).setNegativeButton("Cancel",null).setPositiveButton("Save policy",null).create();if(!showLinked(d,id,null))return;Button save=d.getButton(AlertDialog.BUTTON_POSITIVE);
        Runnable validation=()->{boolean selectedSafe="safe".equals(modes.get(group.getCheckedRadioButtonId()));approval.setVisibility(selectedSafe?View.VISIBLE:View.GONE);save.setEnabled(!selectedSafe||approval.isChecked()&&safe[0]!=null&&safe[0].isEnabled());};group.setOnCheckedChangeListener((g,n)->{approval.setChecked(false);validation.run();});approval.setOnCheckedChangeListener((v,b)->validation.run());validation.run();
        save.setOnClickListener(v->{String choice=modes.get(group.getCheckedRadioButtonId());if(choice==null||!requireProfile(id)||"safe".equals(choice)&&!approval.isChecked())return;d.dismiss();simple("setAutoMode",obj("profileId",id,"autoMode",choice,"confirmAuto","safe".equals(choice)&&approval.isChecked()),"Saved folder policy: "+autoModeLabel(choice));});
    }
    private void clearRecoveryState(){recoveryId="";recoveryFolder="";recoveryExpiry="";historyQuery="";historyAfter="";historyPage=null;historyBack.clear();versionPath="";versionRows=null;versionOffset=0;recoveryLinked=false;recoveryAutoMayShare=false;}
    private void closeRecoveryIdQuietly(String id,LiteClient session){if(id.isEmpty()||session==null)return;BridgeEngine.hold();serial.execute(()->{try{session.action(obj("action","closeLocalRecovery","recoveryId",id));}catch(Exception ignored){}finally{main.post(BridgeEngine::release);}});}
    private void releaseRecoveryQuietly(){String id=recoveryId;LiteClient session=client;clearRecoveryState();closeRecoveryIdQuietly(id,session);}
    private boolean recoveryActive(){if(recoveryId.isEmpty())return false;try{return java.time.Instant.parse(recoveryExpiry).isAfter(java.time.Instant.now());}catch(Exception e){return false;}}
    private void renderRecovery(){
        heading("Version recovery","Recover private prior bytes without reconnecting or trusting a peer.");LinearLayout scope=card();text(scope,"Local-only recovery",17,fg,true);
        if(!recoveryActive()){
            if(!recoveryId.isEmpty())releaseRecoveryQuietly();text(scope,"Select the Android private mirror temporarily. This does not open a peer connection or send file names. Restore always creates a separate filename without overwriting current work.",14,muted,false);
            addButton(scope,"Open local recovery",()->confirm("Open private-mirror recovery?","Read the retained version index for the Android private mirror only for 15 minutes. This does not reconnect, authorize or transmit anything to a peer.","Open recovery",this::startRecovery),true);addButton(scope,"Back to folder links",()->select("folders"),false);return;
        }
        text(scope,recoveryFolder.isEmpty()?"Android private mirror":recoveryFolder,14,muted,false);text(scope,"Expires · "+localTime(recoveryExpiry),12,muted,false);
        if(recoveryAutoMayShare)text(scope,"Safe sync is enabled on an overlapping link. A restored file may be included in a later automatic check. Restoration requires a separate acknowledgement, or turn Safe sync off first.",13,muted,true);
        else if(recoveryLinked)text(scope,"A link includes this mirror. Restored files may appear in later comparisons.",13,muted,false);
        addButton(scope,"Close local recovery",this::closeRecovery,true);
        if(versionRows!=null){renderVersionRows();return;}
        addButton(scope,"Search retained paths…",()->historySearch(false),false);addButton(scope,"Find an exact relative path…",()->historySearch(true),false);
        if(historyPage==null){addButton(scope,"Load retained paths",()->loadHistory("","",0),true);return;}
        JSONArray paths=array(historyPage,"paths");LinearLayout summary=card();text(summary,historyPage.optInt("total")+" retained paths"+(historyQuery.isEmpty()?"":" matching search"),17,fg,true);
        int skipped=historyPage.optInt("skipped");if(skipped>0)text(summary,skipped+" unreadable or unsupported entries skipped by the service.",13,muted,false);if(paths.length()==0)text(summary,"No retained path matches this search.",14,muted,false);
        if(!historyBack.isEmpty())addButton(summary,"Previous page",()->loadHistory(historyQuery,historyBack.peek(),-1),false);String next=historyPage.optString("nextAfter","");if(historyPage.optBoolean("more")&&!next.isEmpty())addButton(summary,"Next page",()->loadHistory(historyQuery,next,1),false);addButton(summary,"Refresh list",()->loadHistory(historyQuery,"",0),false);
        for(int i=0;i<paths.length();i++){JSONObject row=paths.optJSONObject(i);if(row==null)continue;String path=row.optString("path","");LinearLayout c=card();text(c,OfferReview.label(path),15,fg,true);text(c,row.optInt("versions")+" retained versions · "+bytes(row.optLong("previousBytes")),13,muted,false);if(row.optInt("unsettled")>0)text(c,row.optInt("unsettled")+" interrupted writes; inspect before restoring",13,muted,true);addButton(c,"View retained versions",()->loadVersions(path),false);}
    }
    private void startRecovery(){if(client==null||busy)return;LiteClient session=client;perform("Opening local-only recovery…",c->c.action(obj("action","startLocalRecovery")),result->{String id=result.optString("id","");if(id.isEmpty()){toast("No local recovery grant was returned.");return;}if(!"recovery".equals(page)||session!=client){closeRecoveryIdQuietly(id,session);return;}
        clearRecoveryState();recoveryId=id;recoveryFolder=result.optString("folder");recoveryExpiry=result.optString("expiresAt");recoveryLinked=result.optBoolean("linkedFolder");recoveryAutoMayShare=result.optBoolean("autoMayShare");render();loadHistory("","",0);});}
    private void closeRecovery(){final String id=recoveryId;if(id.isEmpty()){select("folders");return;}perform("Closing local recovery…",c->c.action(obj("action","closeLocalRecovery","recoveryId",id)),result->{if(id.equals(recoveryId))clearRecoveryState();if("recovery".equals(page))select("folders");toast("Local recovery closed.");});}
    private void historySearch(boolean exact){
        if(!recoveryActive())return;EditText field=new EditText(host);field.setSingleLine(true);field.setHint(exact?"notes/week-one.md":"Search file paths");field.setFilters(new InputFilter[]{new InputFilter.LengthFilter(exact?1024:256)});if(!exact)field.setText(historyQuery);
        LinearLayout box=column();box.setPadding(dp(20),dp(6),dp(20),dp(8));text(box,exact?"Use the original portable relative path inside the private mirror, not a system path.":"Search the local retained index only.",14,muted,false);box.addView(field,new LinearLayout.LayoutParams(-1,-2));
        AlertDialog d=new AlertDialog.Builder(host).setTitle(exact?"Find an exact path":"Search retained paths").setView(box).setNegativeButton("Cancel",null).setPositiveButton(exact?"Find":"Search",null).create();show(d);d.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{String value=field.getText().toString();try{if(exact)SafeFiles.checkedRelative(value);else if(value.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>256)throw new IOException();}catch(IOException invalid){field.setError(exact?"Enter a portable relative path.":"Search is at most 256 UTF-8 bytes.");return;}d.dismiss();if(exact)loadVersions(value);else loadHistory(value,"",0);});
    }
    private void loadHistory(String query,String after,int direction){if(!recoveryActive()){render();return;}final String id=recoveryId;perform("Reading local retained paths…",c->c.action(obj("action","historyPaths","recoveryId",id,"query",query,"after",after,"limit",32)),result->{if(!id.equals(recoveryId)||!"recovery".equals(page))return;if(direction>0)historyBack.push(historyAfter);else if(direction<0&&!historyBack.isEmpty())historyBack.pop();else if(direction==0)historyBack.clear();historyQuery=query;historyAfter=after;historyPage=result;versionRows=null;versionPath="";versionOffset=0;select("recovery");});}
    private void loadVersions(String path){if(!recoveryActive()){render();return;}final String id=recoveryId;perform("Reading retained versions…",c->obj("versions",c.actionArray(obj("action","listVersions","recoveryId",id,"path",path))),result->{if(!id.equals(recoveryId)||!"recovery".equals(page))return;versionPath=path;versionRows=array(result,"versions");versionOffset=0;select("recovery");});}
    private void renderVersionRows(){
        LinearLayout summary=card();text(summary,OfferReview.label(versionPath),17,fg,true);text(summary,versionRows.length()+" retained versions",14,muted,false);text(summary,"Restore creates a separate verified file in the private mirror. To save externally, use explicit mirror Save. Existing files are never overwritten.",13,muted,false);addButton(summary,"Back to retained paths",()->{versionRows=null;versionPath="";versionOffset=0;select("recovery");},false);
        if(versionRows.length()==0){text(summary,"No retained versions found for this exact path.",14,muted,false);return;}
        int end=Math.min(versionRows.length(),versionOffset+20);text(summary,"Showing "+(versionOffset+1)+"–"+end+" of "+versionRows.length(),12,muted,false);if(versionOffset>0)addButton(summary,"Previous versions",()->{versionOffset=Math.max(0,versionOffset-20);select("recovery");},false);if(end<versionRows.length())addButton(summary,"Next versions",()->{versionOffset=end;select("recovery");},false);
        for(int i=versionOffset;i<end;i++){JSONObject row=versionRows.optJSONObject(i);if(row==null)continue;JSONObject old=row.optJSONObject("previous");LinearLayout c=card();text(c,localTime(row.optString("createdAt","Retained version")),15,fg,true);text(c,bytes(old==null?row.optLong("storedBytes"):old.optLong("size"))+" · "+(row.optBoolean("captured")?"previous bytes retained":"record only"),13,muted,false);boolean settled=row.optBoolean("committed")||row.optBoolean("recovered");text(c,!settled?"Interrupted write · use full workspace for repair":"archive".equals(row.optString("operation"))?"Local copy archived":"Replacement retained",13,muted,false);if(old!=null&&!old.optString("sha256","").isEmpty())text(c,"SHA-256 · "+shortID(old.optString("sha256")),13,muted,false);if(row.optBoolean("captured"))addButton(c,"Restore to a new filename…",()->restoreVersionDialog(row),true);}
    }
    private void restoreVersionDialog(JSONObject row){
        if(!recoveryActive()||versionPath.isEmpty())return;final String id=recoveryId,original=versionPath,version=row.optString("id","");EditText target=new EditText(host);target.setSingleLine(true);target.setFilters(new InputFilter[]{new InputFilter.LengthFilter(1024)});
        try{int slash=original.lastIndexOf('/');String prefix=slash<0?"":original.substring(0,slash+1),leaf=slash<0?original:original.substring(slash+1);JSONObject previous=row.optJSONObject("previous");String hash=previous==null?version:previous.optString("sha256",version);target.setText(prefix+SafeFiles.conflictName(leaf,"restored",hash,1));}catch(Exception e){target.setHint("restored-copy.txt");}
        LinearLayout box=column();box.setPadding(dp(20),dp(6),dp(20),dp(8));text(box,"Restore retained bytes from "+OfferReview.label(original)+" to a new relative filename in the private Android mirror. The service verifies SHA-256 and refuses to overwrite any existing target. Recovery itself is local; if this new file is inside an active link's included paths, later comparisons or Safe automatic sync you already enabled may include it. Turn that link policy off to prevent later automatic sharing.",14,muted,false);box.addView(target,new LinearLayout.LayoutParams(-1,-2));
        TextView exact=label("Exact new path: "+OfferReview.label(target.getText().toString()),12,muted,false);box.addView(exact,new LinearLayout.LayoutParams(-1,-2));target.addTextChangedListener(new android.text.TextWatcher(){public void beforeTextChanged(CharSequence s,int start,int count,int after){}public void onTextChanged(CharSequence s,int start,int before,int count){exact.setText("Exact new path: "+OfferReview.label(s.toString()));}public void afterTextChanged(android.text.Editable s){}});
        CheckBox confirm=new CheckBox(host);confirm.setText("Create a separate local copy; do not overwrite current work");box.addView(confirm,new LinearLayout.LayoutParams(-1,-2));CheckBox linkedAck=new CheckBox(host);linkedAck.setText("I understand an existing Safe sync link may automatically share this restored file later");linkedAck.setVisibility(recoveryLinked?View.VISIBLE:View.GONE);box.addView(linkedAck,new LinearLayout.LayoutParams(-1,-2));ScrollView scroll=new ScrollView(host);scroll.addView(box);
        AlertDialog d=new AlertDialog.Builder(host).setTitle("Restore retained version").setView(scroll).setNegativeButton("Cancel",null).setPositiveButton("Restore new copy",null).create();show(d);Button restore=d.getButton(AlertDialog.BUTTON_POSITIVE);restore.setEnabled(false);Runnable validate=()->restore.setEnabled(confirm.isChecked()&&(!recoveryAutoMayShare||linkedAck.isChecked()));confirm.setOnCheckedChangeListener((v,b)->validate.run());linkedAck.setOnCheckedChangeListener((v,b)->validate.run());
        restore.setOnClickListener(v->{String path=target.getText().toString();try{SafeFiles.checkedRelative(path);if(SafeFiles.fold(path).equals(SafeFiles.fold(original)))throw new IOException();}catch(IOException invalid){target.setError("Choose a different valid relative filename.");return;}if(!confirm.isChecked()||recoveryAutoMayShare&&!linkedAck.isChecked())return;boolean acknowledged=recoveryLinked&&linkedAck.isChecked();d.dismiss();perform("Restoring verified local copy…",c->c.action(obj("action","restoreVersion","recoveryId",id,"path",original,"versionId",version,"targetPath",path,"confirmLinkedRestore",acknowledged)),result->{toast("Verified local copy restored: "+OfferReview.label(result.optString("path",path)));if(id.equals(recoveryId)&&"recovery".equals(page))render();});});
    }
    private void newProfile(){
        LinearLayout box=column();box.setPadding(dp(20),dp(6),dp(20),dp(8));
        EditText name=new EditText(host);name.setHint("Matching link name");name.setSingleLine(true);name.setFilters(new InputFilter[]{new InputFilter.LengthFilter(80)});box.addView(name,new LinearLayout.LayoutParams(-1,-2));
        List<String> ids=new ArrayList<>(),names=new ArrayList<>();JSONArray ps=peers();
        for(int i=0;i<ps.length();i++){JSONObject p=ps.optJSONObject(i);if(p!=null&&p.optBoolean("trusted",true)){ids.add(p.optString("id"));names.add(p.optString("name",shortID(p.optString("id")))+" · "+shortID(p.optString("id")));}}
        if(ids.isEmpty()){toast("Pair a trusted device first.");return;}
        Spinner peer=new Spinner(host);ArrayAdapter<String> adapter=new ArrayAdapter<>(host,android.R.layout.simple_spinner_item,names);adapter.setDropDownViewResource(android.R.layout.simple_spinner_dropdown_item);peer.setAdapter(adapter);box.addView(peer,new LinearLayout.LayoutParams(-1,dp(52)));
        text(box,"Optional network exclusions",14,fg,true);EditText exclusions=new EditText(host);exclusions.setHint(".git\nnode_modules\nprivate/report.txt");exclusions.setMinLines(3);exclusions.setMaxLines(6);exclusions.setInputType(android.text.InputType.TYPE_CLASS_TEXT|android.text.InputType.TYPE_TEXT_FLAG_MULTI_LINE|android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);exclusions.setFilters(new InputFilter[]{new InputFilter.LengthFilter(32768)});box.addView(exclusions,new LinearLayout.LayoutParams(-1,-2));
        text(box,"One exact relative file or subtree per line, no wildcards or absolute paths. Use matching exclusions on both devices. Local SAF mirror import/save may still copy the full selected tree privately; excluded paths never enter linked network sync. To change scope remove and recreate matching links.",13,muted,false);
        text(box,"The peer may compare only included private mirror paths. No entire-phone access is granted.",14,muted,false);CheckBox approved=new CheckBox(host);approved.setText("Allow this peer to compare included paths");box.addView(approved,new LinearLayout.LayoutParams(-1,-2));ScrollView scroll=new ScrollView(host);scroll.addView(box);
        AlertDialog d=new AlertDialog.Builder(host).setTitle("Create folder link").setView(scroll).setNegativeButton("Cancel",null).setPositiveButton("Create",null).create();
        show(d);Button create=d.getButton(AlertDialog.BUTTON_POSITIVE);create.setEnabled(false);
        approved.setOnCheckedChangeListener((v,checked)->create.setEnabled(checked));
        create.setOnClickListener(v->{
            String value=name.getText().toString().trim();if(value.isEmpty()){name.setError("Enter matching link name");return;}
            JSONArray paths=new JSONArray();int bytes=0;try{for(String line:exclusions.getText().toString().split("\\r?\\n",-1)){if(line.isEmpty())continue;SafeFiles.checkedRelative(line);bytes+=line.getBytes(java.nio.charset.StandardCharsets.UTF_8).length;if(paths.length()>=128||bytes>32768)throw new IOException();paths.put(line);}}catch(IOException invalid){exclusions.setError("Use valid relative file/subtree paths; at most 128 entries / 32 KiB.");return;}
            String id=ids.get(peer.getSelectedItemPosition());if(!trusted(id)){toast("That device is no longer trusted.");return;}d.dismiss();perform("Creating folder link…",c->c.action(obj("action","addProfile","name",value,"peerId",id,"root","","exclusions",paths)),r->{select("folders");toast("Folder link created. Compare matching link and exclusions on the other device.");});
        });
    }
    private void previewFolder(JSONObject profile){
        String id=profile.optString("id");if(!requireProfile(id))return;
        perform("Comparing private mirror…",c->c.action(obj("action","previewSync","id",id)),plan->{
            if(!active||!requireProfile(id))return;
            JSONArray actions=array(plan,"actions");String planID=plan.optString("planId","");
            if(actions.length()==0){toast("No folder changes to queue.");return;}
            StringBuilder list=new StringBuilder(actions.length()+" reviewed changes. No files are deleted by this action.\n\n");
            int actionable=0;
            for(int i=0;i<Math.min(MAX_REVIEW,actions.length());i++){
                JSONObject a=actions.optJSONObject(i);if(a==null)continue;String kind=a.optString("kind","change");
                if("send".equals(kind)||"receive".equals(kind)||"conflict".equals(kind))actionable++;
                list.append(kind).append(" · ").append(OfferReview.label(a.optString("path"))).append("\n");
                String reason=a.optString("reason","");if(!reason.isEmpty())list.append(reason).append("\n");
            }
            if(actions.length()>MAX_REVIEW||planID.isEmpty()){
                showLinked(new AlertDialog.Builder(host).setTitle("Use complete workspace").setMessage("This plan has "+actions.length()+" entries. Review every change in the full workspace; nothing was queued.").setNegativeButton("Cancel",null).setPositiveButton("Full workspace",(d,w)->host.openFullWorkspace()).create(),id,null);return;
            }
            if(actionable==0){showLinked(new AlertDialog.Builder(host).setTitle("Review-only changes").setMessage(list.toString()+"\nNo transfer is queued. Use the full workspace for archive review.").setPositiveButton("Done",null).create(),id,null);return;}
            confirmReviewed(id,"Review folder comparison",list+"\nTransfers will be offered for explicit receiver approval. Conflicts preserve independent content; no automatic deletion.", "Queue reviewed offers",()->{if(requireProfile(id))perform("Queuing reviewed folder offers…",c->{if(!activeProfile(c.state(),id))throw new IOException("This link is inactive.");return c.action(obj("action","applySync","id",id,"planId",planID));},r->{select("activity");toast("Reviewed changes queued · "+r.optInt("outgoing")+" outgoing / "+r.optInt("incoming")+" incoming.");});});
        });
    }
    private LinkedReview.Plan linkedPlan(JSONObject detail,JSONObject preview,OfferReview.Snapshot receipt)throws Exception{
        JSONArray entries=preview.optJSONArray("incoming");if(entries==null||entries.length()!=receipt.count)throw new IOException("The linked review omitted receipt entries.");
        JSONObject progress=detail.optJSONObject("progress");if(progress==null)throw new IOException("Verified staged paths are unavailable.");
        List<LinkedReview.Row> rows=new ArrayList<>(entries.length());
        for(int i=0;i<entries.length();i++){
            JSONObject row=entries.getJSONObject(i);String original=jsonText(row,"original",false),source=jsonText(row,"source",false);JSONObject done=progress.optJSONObject(original);
            if(done==null||!jsonBoolean(done,"done",false)||!source.equals(jsonText(done,"publishedPath",false)))throw new IOException("The linked review has a different verified staged path.");
            List<String> choices=new ArrayList<>();if(row.has("choices")&&!row.isNull("choices")){JSONArray allowed=row.optJSONArray("choices");if(allowed==null||allowed.length()>2)throw new IOException("Unsupported linked choices.");for(int j=0;j<allowed.length();j++){Object choice=allowed.get(j);if(!(choice instanceof String))throw new IOException("Unsupported linked choice.");choices.add((String)choice);}}
            rows.add(new LinkedReview.Row(original,jsonText(row,"originalPath",false),source,jsonText(row,"target",false),jsonText(row,"kind",false),jsonText(row,"reason",false),jsonText(row,"resolution",true),fileEntry(row.optJSONObject("file")),optionalEntry(row,"expected"),optionalEntry(row,"primaryExpected"),choices,jsonBoolean(row,"alreadyApplied",true)));
        }
        java.time.Instant expiry;try{expiry=java.time.Instant.parse(jsonText(preview,"expiresAt",false));}catch(Exception e){throw new IOException("The linked review expiry is invalid.");}
        return LinkedReview.checked(jsonText(preview,"planId",false),jsonText(preview,"profileId",false),jsonText(preview,"offerId",false),expiry,java.time.Instant.now(),receipt,rows);
    }
    private void reviewIncoming(JSONObject summary){
        final String id=summary.optString("id"),profileID=summary.optString("profileId"),peer=summary.optString("peerId"),profile=summary.optString("profile");final int expectedCount=count(summary);final long expectedTotal=rowTotal(summary);
        if(!summary.optBoolean("syncReview")||!requireProfile(profileID))return;
        AtomicReference<LinkedReview.Plan> reviewed=new AtomicReference<>();
        perform("Preparing complete linked-folder review…",c->{
            JSONObject detail=c.action(obj("action","transferDetails","id",id,"direction","incoming"));OfferReview.Snapshot receipt=offerSnapshot(detail,true);receipt.checkSummary(id,peer,profile,profileID,expectedCount,expectedTotal);
            JSONObject plan=c.action(obj("action","reviewIncoming","id",id));reviewed.set(linkedPlan(detail,plan,receipt));return plan;
        },result->{LinkedReview.Plan plan=reviewed.get();if(plan!=null&&active&&requireProfile(profileID))showLinkedPage(new LinkedReview.Session(plan),0);});
    }
    private void linkedHash(LinearLayout parent,String prefix,OfferReview.Entry file){if(file==null)return;text(parent,prefix+" · "+bytes(file.size)+" ("+file.size+" bytes)",12,muted,true);TextView value=label(fingerprint(file.sha256),11,muted,false);value.setTypeface(Typeface.MONOSPACE);value.setContentDescription(prefix+" exact SHA-256 "+file.sha256);parent.addView(value,new LinearLayout.LayoutParams(-1,-2));}
    private boolean currentLinked(LinkedReview.Session s){
        if(destroyed||!active||!requireProfile(s.plan.profileId)){s.cancel();return false;}
        if(!s.plan.current(java.time.Instant.now())){s.cancel();showActionError("This review expired. Reopen the update for a fresh comparison. Nothing was approved.");return false;}return true;
    }
    private void showLinkedPage(LinkedReview.Session s,int pageNo){
        if(!currentLinked(s)||!s.canOpen(pageNo))return;
        LinkedReview.Plan p=s.plan;boolean last=pageNo==s.pages()-1;
        ScrollView scroll=new ScrollView(host);LinearLayout list=column();list.setPadding(dp(18),dp(6),dp(18),dp(14));scroll.addView(list);
        text(list,"From "+peerName(p.receipt.peerId)+" · "+OfferReview.label(p.receipt.profile),15,fg,true);
        if(pageNo==0){text(list,"Device fingerprint · "+fingerprint(p.receipt.peerId),12,muted,false);text(list,"These bytes are staged privately. Nothing is applied until the final review. External files are unchanged until an explicit Save.",14,muted,false);}
        text(list,p.rows.size()+" files · "+bytes(p.receipt.total)+" · page "+(pageNo+1)+" of "+s.pages(),14,fg,true);
        if(p.page(pageNo).stream().anyMatch(r->OfferReview.hasSpacing(r.original)||OfferReview.hasSpacing(r.target)))text(list,OfferReview.SPACING_LEGEND,12,muted,false);
        int ordinal=pageNo*LinkedReview.PAGE_SIZE;
        for(LinkedReview.Row r:p.page(pageNo)){
            LinearLayout item=column();item.setPadding(0,dp(9),0,dp(10));list.addView(item,new LinearLayout.LayoutParams(-1,-2));
            text(item,(++ordinal)+". "+OfferReview.label(r.original),16,fg,true);text(item,LinkedReview.effect(r),14,fg,true);
            text(item,LiteClient.safeMessage(r.reason),13,muted,false);
            if(!r.target.equals(r.original))text(item,"Separate destination · "+OfferReview.label(r.target),13,fg,true);
            linkedHash(item,"Verified peer bytes",r.incoming);linkedHash(item,r.alreadyApplied?"Prior reviewed destination (historical)":"Reviewed local destination",r.expected);linkedHash(item,"Reviewed local original",r.primaryExpected);
            if(!r.choices.isEmpty()){
                RadioGroup options=new RadioGroup(host);options.setOrientation(RadioGroup.VERTICAL);item.addView(options,new LinearLayout.LayoutParams(-1,-2));
                Map<Integer,String> values=new HashMap<>();for(String choice:r.choices){RadioButton rb=new RadioButton(host);rb.setId(View.generateViewId());rb.setMinHeight(dp(48));rb.setText(LinkedReview.choiceCaption(choice)+(choice.equals(r.defaultChoice())?" (default)":"")+"\n"+LinkedReview.choiceNote(r,choice));rb.setTextColor(fg);if(!p.choiceFits(r,choice)){rb.setEnabled(false);rb.append("\nUnavailable: another reviewed file uses this original name.");}values.put(rb.getId(),choice);options.addView(rb,new RadioGroup.LayoutParams(-1,-2));if(choice.equals(s.selected(r)))options.check(rb.getId());}
                options.setOnCheckedChangeListener((g,id)->{String value=values.get(id);if(value!=null)s.choose(pageNo,r.original,value);});
            }
        }
        TextView foot=label("Scroll to the end of this page before continuing.",12,muted,false);list.addView(foot,new LinearLayout.LayoutParams(-1,-2));
        AlertDialog.Builder build=new AlertDialog.Builder(host).setTitle("Linked update · "+(pageNo+1)+"/"+s.pages()).setView(scroll).setNegativeButton("Cancel",(d,w)->s.cancel()).setPositiveButton(last?"Finish review":"Next page",null).setOnCancelListener(d->s.cancel());
        if(pageNo>0)build.setNeutralButton("Previous",(d,w)->showLinkedPage(s,pageNo-1));
        AlertDialog d=build.create();if(!showLinked(d,p.profileId,s::cancel))return;Button next=d.getButton(AlertDialog.BUTTON_POSITIVE);next.setEnabled(false);
        Runnable update=()->{if(!d.isShowing())return;if(scroll.getHeight()>0&&list.getHeight()>0&&!scroll.canScrollVertically(1))s.markVisible(pageNo);next.setEnabled(s.viewed(pageNo));};
        scroll.setOnScrollChangeListener((v,x,y,ox,oy)->update.run());scroll.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->update.run());scroll.post(update);
        next.setOnClickListener(v->{if(!s.viewed(pageNo))return;d.dismiss();if(last)showLinkedConsent(s);else showLinkedPage(s,pageNo+1);});
    }
    private void showLinkedConsent(LinkedReview.Session s){
        if(!currentLinked(s)||!s.complete())return;LinkedReview.Plan p=s.plan;int last=s.pages()-1,n=s.primaryChanges();
        ScrollView scroll=new ScrollView(host);LinearLayout list=column();list.setPadding(dp(18),dp(6),dp(18),dp(14));scroll.addView(list);
        text(list,"Apply to the private Android mirror?",17,fg,true);text(list,OfferReview.label(p.receipt.profile)+" · "+peerName(p.receipt.peerId)+" · "+p.rows.size()+" reviewed files · "+bytes(p.receipt.total),14,muted,false);
        if(n!=0){text(list,"Nondefault original-name changes: "+n,15,fg,true);for(LinkedReview.Row r:p.rows){String value=s.selected(r);if(!value.equals(r.defaultChoice()))text(list,LinkedReview.choiceCaption(value)+" · "+OfferReview.label(r.original),13,fg,false);}}
        text(list,"Only the reviewed changes can apply. Existing originals selected for replacement retain their prior bytes. No deletion is performed. A separate Save is required for external storage.",13,muted,false);
        CheckBox all=new CheckBox(host);all.setText("I reviewed every page and approve this exact update");list.addView(all,new LinearLayout.LayoutParams(-1,-2));
        CheckBox changed=new CheckBox(host);if(n>0){changed.setText("I separately authorize the "+n+" listed original-name changes");list.addView(changed,new LinearLayout.LayoutParams(-1,-2));}
        AlertDialog d=new AlertDialog.Builder(host).setTitle("Confirm linked update").setView(scroll).setNegativeButton("Cancel",(x,w)->s.cancel()).setNeutralButton("Back to review",(x,w)->showLinkedPage(s,last)).setPositiveButton("Apply update",null).setOnCancelListener(x->s.cancel()).create();
        if(!showLinked(d,p.profileId,s::cancel))return;Button apply=d.getButton(AlertDialog.BUTTON_POSITIVE);apply.setEnabled(false);Runnable validate=()->apply.setEnabled(s.canApprove(last,all.isChecked(),changed.isChecked(),java.time.Instant.now()));
        all.setOnCheckedChangeListener((v,on)->validate.run());changed.setOnCheckedChangeListener((v,on)->validate.run());
        apply.setOnClickListener(v->{if(!p.current(java.time.Instant.now())){d.dismiss();s.cancel();showActionError("This review expired. Reopen the update; nothing was approved.");return;}if(!s.approve(last,all.isChecked(),changed.isChecked(),java.time.Instant.now()))return;d.dismiss();
            perform("Verifying exact receipt and applying reviewed changes…",c->{
                JSONObject detail=c.action(obj("action","transferDetails","id",p.offerId,"direction","incoming"));OfferReview.Snapshot fresh=offerSnapshot(detail,true);
                JSONObject stages=detail.optJSONObject("progress");for(LinkedReview.Row r:p.rows){JSONObject staged=stages==null?null:stages.optJSONObject(r.original);if(staged==null||!jsonBoolean(staged,"done",false)||!r.source.equals(jsonText(staged,"publishedPath",false)))throw new IOException("Verified staged paths changed. No update was submitted.");}
                JSONObject live=c.state();boolean permit=false;JSONArray links=array(live,"profiles");for(int i=0;i<links.length();i++){JSONObject q=links.optJSONObject(i);if(q!=null&&p.profileId.equals(q.optString("id"))&&p.receipt.peerId.equals(q.optString("peerId"))&&q.optBoolean("enabled",false)&&trusted(live,p.receipt.peerId)){permit=true;break;}}
                Map<String,String> choices=s.authorize(fresh,permit,java.time.Instant.now());JSONObject args=obj("action","commitIncoming","profileId",p.profileId,"planId",p.planId);if(!choices.isEmpty()){args.put("choices",new JSONObject(choices));args.put("confirmConflict",true);}return c.action(args);
            },r->{select("folders");toast("Reviewed update: "+array(r,"applied").length()+" applied · "+array(r,"skipped").length()+" unchanged · "+array(r,"versions").length()+" prior versions retained.");});
        });
    }
    private void confirmReviewed(String profileId,String title,String message,String positive,Runnable apply){
        LinearLayout box=column();box.setPadding(dp(20),dp(6),dp(20),dp(8));
        ScrollView details=new ScrollView(host);TextView t=label(message,14,fg,false);details.addView(t,new ScrollView.LayoutParams(-1,-2));
        box.addView(details,new LinearLayout.LayoutParams(-1,dp(280)));
        CheckBox checked=new CheckBox(host);checked.setText("I reviewed the listed changes");box.addView(checked,new LinearLayout.LayoutParams(-1,-2));
        AlertDialog d=new AlertDialog.Builder(host).setTitle(title).setView(box).setNegativeButton("Cancel",null).setPositiveButton(positive,(x,w)->{if(checked.isChecked())apply.run();}).create();
        if(!showLinked(d,profileId,null))return;Button b=d.getButton(AlertDialog.BUTTON_POSITIVE);b.setEnabled(false);checked.setOnCheckedChangeListener((v,on)->b.setEnabled(on));
    }

    private void renderSettings(){
        heading("Settings","Native transfer mode is built for essential local file sharing.");
        LinearLayout full=card();text(full,"Full workspace",17,fg,true);text(full,"Try the complete WebView interface for large outbound folder comparisons, archive review and version-record repair. Native mode remains available if Android cannot render it.",14,muted,false);addButton(full,"Open full workspace",host::openFullWorkspace,true);
        LinearLayout device=card();text(device,"This device",17,fg,true);
        text(device,self().optString("name","Android"),14,muted,false);
        addButton(device,"Change device name",()->editSetting("Device name",self().optString("name","Android"),
                value->simple("settings",obj("deviceName",value),"Device name updated")),false);
        JSONObject config=state.optJSONObject("settings");boolean discover=config!=null&&config.optBoolean("discovery",true);
        text(device,discover?"Discoverable on this local network":"Local discovery disabled; verified invitations still work.",13,muted,false);
        addButton(device,discover?"Turn discovery off":"Turn discovery on",()->simple("settings",obj("discovery",!discover),"Discovery setting updated"),false);
        int rate=config==null?0:config.optInt("sendLimitKiB",0);
        text(device,rate==0?"Send speed: unlimited":"Send speed limit: "+rate+" KiB/s",13,muted,false);
        addButton(device,"Change send speed limit",()->editSetting("KiB/s (0 unlimited)",String.valueOf(rate),value->{
            try{int n=Integer.parseInt(value);if(n!=0&&(n<64||n>100000))throw new NumberFormatException();simple("settings",obj("sendLimitKiB",n),"Send speed limit updated");}
            catch(NumberFormatException e){toast("Enter 0 or 64–100000 KiB/s.");}
        }),false);
        LinearLayout bg=card();text(bg,"Background transfers",17,fg,true);
        text(bg,BridgeEngine.isBackground()?"Visible foreground service enabled. Stop it here or in its notification.":"Transfers pause when you leave the app unless you enable the visible foreground service.",14,muted,false);
        addButton(bg,BridgeEngine.isBackground()?"Stop background mode":"Keep transfers running",()->host.runLiteNative(BridgeEngine.isBackground()?"disableBackground":"enableBackground"),false);
        LinearLayout folders=card();text(folders,"Android private mirror",17,fg,true);
        JSONObject info=host.liteSafStatus();boolean linked=info.optBoolean("linked"),granted=info.optBoolean("granted");
        text(folders,!linked?"No selected folder":granted?"Original folder authorized":"Original folder retained · access revoked",14,muted,false);
        text(folders,"Import updates private copies with version retention. Save never overwrites external documents. Native mode supports reviewed links, bounded sync-policy consent and local-only restore; incoming conflicts are reviewed separately before any original-name change.",14,muted,false);
        addButton(folders,"Folder links",()->select("folders"),true);
        addButton(folders,"Local-only version recovery",()->select("recovery"),false);
        addButton(folders,"Choose/re-authorize local folder…",()->host.runLiteNative("chooseSyncFolder"),false);
        if(granted){
            addButton(folders,"Import into private mirror",()->host.runLiteNative("importSyncFolder"),false);
            addButton(folders,"Save mirror copies",()->host.runLiteNative("exportSyncFolder"),false);
            addButton(folders,"Revoke folder permission",()->host.runLiteNative("forgetSyncFolder"),false);
        }
        if(info.optBoolean("historyAvailable"))addButton(folders,"Save previous mirror versions…",()->host.runLiteNative("exportMirrorHistory"),false);
        selectCardNote();
    }
    interface SettingValue{void accept(String value);}
    private void editSetting(String label,String current,SettingValue receiver){
        EditText field=new EditText(host);field.setText(current);field.setSingleLine(true);field.setFilters(new InputFilter[]{new InputFilter.LengthFilter(100)});field.selectAll();
        LinearLayout box=column();box.setPadding(dp(20),dp(8),dp(20),dp(8));box.addView(field,new LinearLayout.LayoutParams(-1,-2));
        show(new AlertDialog.Builder(host).setTitle(label).setView(box).setNegativeButton("Cancel",null).setPositiveButton("Save",(d,w)->receiver.accept(field.getText().toString().trim())).create());
    }
    private void selectCardNote(){LinearLayout c=card();text(c,"Private and offline",17,fg,true);text(c,"No account or central relay. The native interface talks only to the app's authenticated loopback service; peer transfers use the same pinned TLS engine.",14,muted,false);}
    void nativeResult(JSONObject r){
        if(destroyed)return;
        String message=r.optString("message",r.optBoolean("ok")?"Done.":"Android action did not complete.");
        if(message.length()>120||r.has("failed"))show(new AlertDialog.Builder(host).setTitle(r.optBoolean("ok")?"Android storage result":"Android action result").setMessage(message).setPositiveButton("Done",null).create());else toast(message);
        render();
    }

    interface Work{JSONObject run(LiteClient client)throws Exception;}
    interface Finish{void done(JSONObject result);}
    private void perform(String label,Work work,Finish finish){
        if(busy||client==null||destroyed){toast("Finish the current action or reconnect first.");return;}
        LiteClient c=client;busy=true;working=label;render();BridgeEngine.hold();
        serial.execute(()->{
            JSONObject r=null,s=null;Exception error=null;
            try{r=work.run(c);}catch(Exception e){error=e;}
            try{s=c.state();}catch(Exception ignored){}
            final JSONObject result=r,next=s;final Exception failure=error;
            main.post(()->{
                BridgeEngine.release();if(destroyed)return;busy=false;working="";if(next!=null)applyState(next);render();
                if(failure==null){if(finish!=null)finish.done(result);}else showActionError(LiteClient.safeMessage(failure.getMessage()));
            });
        });
    }
    private void simple(String action,JSONObject args,String message){
        try{args.put("action",action);}catch(JSONException ignored){}
        perform("Working locally…",c->c.action(args),r->toast(message));
    }
    private void showActionError(String message){if(destroyed)return;if(LiteClient.isLimitMessage(message)||message.length()>180){if(!active){pendingError=message;return;}show(new AlertDialog.Builder(host).setTitle(LiteClient.isLimitMessage(message)?"Folder exceeds sync limits":"Action could not complete").setMessage(message).setPositiveButton("Done",null).create());}else toast(message);}
    private void confirm(String title,String message,String positive,Runnable yes){
        show(new AlertDialog.Builder(host).setTitle(title).setMessage(message).setNegativeButton("Cancel",null).setPositiveButton(positive,(d,w)->yes.run()).create());
    }
    private void show(AlertDialog d){showDialog(d,"",null);}
    private boolean showLinked(AlertDialog d,String profile,Runnable cancel){if(!requireProfile(profile)){if(cancel!=null)cancel.run();return false;}return showDialog(d,profile,cancel);}
    private boolean showDialog(AlertDialog d,String profile,Runnable cancel){if(destroyed||!active){if(cancel!=null)cancel.run();return false;}AlertDialog previous=dialog;if(previous!=null&&previous!=d&&previous.isShowing())previous.dismiss();dialog=d;linkedDialogProfile=profile;cancelLinkedDialog=cancel;d.setOnDismissListener(x->{if(dialog==d){dialog=null;linkedDialogProfile="";cancelLinkedDialog=null;}});d.show();return true;}
    private void toast(String text){if(!destroyed&&text!=null&&!text.isEmpty())Toast.makeText(host,text,Toast.LENGTH_LONG).show();}
}
