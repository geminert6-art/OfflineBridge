package org.offlinebridge.app;

import android.Manifest;
import android.app.*;
import android.content.*;
import android.content.pm.PackageManager;
import android.content.res.Configuration;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Typeface;
import android.net.Uri;
import android.net.http.SslError;
import android.os.*;
import android.provider.DocumentsContract;
import android.provider.MediaStore;
import android.view.*;
import android.webkit.*;
import android.widget.*;

import org.json.*;
import java.io.ByteArrayInputStream;
import java.io.FileOutputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * OfflineBridge Android shell. A single authenticated local HTTP origin is
 * allowed; native functions are exposed only via a transferred message port,
 * never a globally injected Java interface. File chooser and folder operations
 * require explicit platform selection and native confirmation.
 */
public final class MainActivity extends Activity {
    private static final int PICK_FILES=1001, TAKE_QR=1002, PICK_INBOX_FOLDER=1003,
            PICK_SYNC_FOLDER=1004, ASK_NOTIFICATION=1005, PICK_HISTORY_FOLDER=1006, PICK_LITE_FILES=1007,
            PICK_LITE_QR=1008, TAKE_LITE_QR=1009;
    private static final int MAX_PICK=512;
    private final ExecutorService io=Executors.newSingleThreadExecutor(r -> {
        Thread t=new Thread(r,"offlinebridge-saf");t.setDaemon(true);return t;
    });
    private FrameLayout root;
    private LinearLayout startup;
    private TextView startupTitle, startupBody;
    private ProgressBar spinner;
    private Button retry,liteButton;
    private WebView web;
    private LiteDesk lite;
    private boolean engineAvailable,liteConnecting;
    private SharedPreferences interfacePrefs;
    private boolean desiredFull,explicitFullChoice,webAttemptFailed;
    private Runnable webTimeout;
    private volatile String origin;
    private long loadedGeneration=-1;
    private WebMessagePort nativePort;
    private boolean started, resumed, destroyed, pendingLaunch, refreshAfterError, pageFailed;
    private int rendererFailures;
    private boolean pickerHold;
    private ValueCallback<Uri[]> chooser;
    private CaptureProvider.Capture capture;
    private SafWorkspace saf;
    private String pendingNative;
    private String pendingAction;
    private WebMessagePort pendingPort;
    private AtomicBoolean operationCancelled;
    private AlertDialog nativeDialog;
    private AlertDialog sharePrompt,modeDialog;
    private Uri[] pendingShare;
    private boolean operationHold;
    private int bgColor,fgColor,subColor,accentColor;

    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        interfacePrefs=getSharedPreferences("offlinebridge_interface",MODE_PRIVATE);
        desiredFull=modeState().coldFull();
        boolean night=(getResources().getConfiguration().uiMode&Configuration.UI_MODE_NIGHT_MASK)==Configuration.UI_MODE_NIGHT_YES;
        bgColor=Color.parseColor(night?"#172723":"#F7F5F0");
        fgColor=Color.parseColor(night?"#F3F8F1":"#1D3932");
        subColor=Color.parseColor(night?"#B9C8BF":"#63736D");
        accentColor=Color.parseColor(night?"#D9F1B1":"#1D6B52");
        configureWindow(night);
        root=new FrameLayout(this);
        root.setBackgroundColor(bgColor);
        root.setOnApplyWindowInsetsListener((v,insets)->{
            if(Build.VERSION.SDK_INT>=30){
                android.graphics.Insets i=insets.getInsets(WindowInsets.Type.systemBars()|
                        WindowInsets.Type.displayCutout()|WindowInsets.Type.ime());
                v.setPadding(i.left,i.top,i.right,i.bottom);
            } else v.setPadding(insets.getSystemWindowInsetLeft(),insets.getSystemWindowInsetTop(),
                    insets.getSystemWindowInsetRight(),insets.getSystemWindowInsetBottom());
            return insets;
        });
        setContentView(root);
        root.requestApplyInsets();
        saf=new SafWorkspace(this,BridgeEngine.stateDir(this));
        createStartup();
        if(Build.VERSION.SDK_INT>=33)getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT,this::handleBack);
        showStartup("Starting OfflineBridge","Unlocking your local workspace…",false);
        if(saved==null)captureShare(getIntent());
        setIntent(new Intent(this,MainActivity.class));
    }

    private void configureWindow(boolean night) {
        Window window=getWindow();
        window.setStatusBarColor(bgColor);
        window.setNavigationBarColor(bgColor);
        if(Build.VERSION.SDK_INT>=30) {
            // Install the DecorView before querying its insets controller.
            // PhoneWindow.getInsetsController() can throw before the decor
            // exists (reproduced on API34); the controller is applied after
            // attachment as well, without blocking Activity startup.
            View decor=window.getDecorView();
            window.setDecorFitsSystemWindows(false);
            decor.post(()->{
                if(destroyed)return;
                WindowInsetsController c=decor.getWindowInsetsController();
                if(c!=null) {
                    int mask=WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS|WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
                    c.setSystemBarsAppearance(night?0:mask,mask);
                }
            });
        } else {
            int flags=View.SYSTEM_UI_FLAG_LAYOUT_STABLE|View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN|
                    View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION;
            if(!night) flags|=View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR|View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR;
            window.getDecorView().setSystemUiVisibility(flags);
        }
    }

    private int dp(float value){return (int)(value*getResources().getDisplayMetrics().density+0.5f);}
    private TextView text(String value,float size,int color,int weight) {
        TextView t=new TextView(this); t.setText(value); t.setTextSize(size);t.setTextColor(color);
        t.setTypeface(Typeface.create("sans-serif",weight));t.setGravity(Gravity.CENTER);
        t.setIncludeFontPadding(true);return t;
    }
    private void createStartup(){
        startup=new LinearLayout(this);startup.setOrientation(LinearLayout.VERTICAL);startup.setGravity(Gravity.CENTER);
        startup.setBackgroundColor(bgColor);
        startup.setPadding(dp(28),dp(24),dp(28),dp(24));
        FrameLayout.LayoutParams p=new FrameLayout.LayoutParams(-1,-1);root.addView(startup,p);
        ImageView icon=new ImageView(this);icon.setImageResource(R.drawable.ic_launcher);
        icon.setContentDescription("OfflineBridge");startup.addView(icon,new LinearLayout.LayoutParams(dp(80),dp(80)));
        startupTitle=text("OfflineBridge",24,fgColor,Typeface.BOLD);
        LinearLayout.LayoutParams tp=new LinearLayout.LayoutParams(-1,-2); tp.topMargin=dp(24); startup.addView(startupTitle,tp);
        startupBody=text("",15,subColor,Typeface.NORMAL); startupBody.setLineSpacing(dp(3),1f);
        LinearLayout.LayoutParams bp=new LinearLayout.LayoutParams(-1,-2);bp.topMargin=dp(8);startup.addView(startupBody,bp);
        spinner=new ProgressBar(this);spinner.setIndeterminateTintList(android.content.res.ColorStateList.valueOf(accentColor));
        spinner.setContentDescription("Starting local engine");LinearLayout.LayoutParams sp=new LinearLayout.LayoutParams(dp(34),dp(34));sp.topMargin=dp(24);startup.addView(spinner,sp);
        retry=new Button(this);retry.setText("Retry");retry.setAllCaps(false);styleStartupButton(retry,true);
        retry.setOnClickListener(v->{rendererFailures=0;refreshAfterError=false;webAttemptFailed=false;destroyWeb();if(desiredFull)launch(true);else launchNativeDefault();});
        LinearLayout.LayoutParams rp=new LinearLayout.LayoutParams(-2,-2);rp.topMargin=dp(16);startup.addView(retry,rp);
        liteButton=new Button(this);liteButton.setText("Use native transfer mode");liteButton.setAllCaps(false);styleStartupButton(liteButton,false);
        liteButton.setOnClickListener(v->showLite(true));
        LinearLayout.LayoutParams lp=new LinearLayout.LayoutParams(-2,-2);lp.topMargin=dp(10);startup.addView(liteButton,lp);
        liteButton.setVisibility(View.GONE);
    }

    private void styleStartupButton(Button b,boolean primary){
        boolean dark=(getResources().getConfiguration().uiMode&Configuration.UI_MODE_NIGHT_MASK)==Configuration.UI_MODE_NIGHT_YES;
        android.graphics.drawable.GradientDrawable shape=new android.graphics.drawable.GradientDrawable();
        shape.setCornerRadius(dp(14));
        shape.setColor(primary?accentColor:Color.parseColor(dark?"#1D3932":"#FFFFFF"));
        if(!primary)shape.setStroke(dp(1),Color.parseColor(dark?"#35554B":"#DCE4DB"));
        b.setTextColor(primary?(dark?Color.parseColor("#1D3932"):Color.WHITE):fgColor);
        b.setBackground(new android.graphics.drawable.RippleDrawable(android.content.res.ColorStateList.valueOf(Color.parseColor("#221D3932")),shape,null));
        b.setStateListAnimator(null);b.setPadding(dp(16),dp(8),dp(16),dp(8));
    }
    private void showStartup(String title,String description,boolean failure){
        if(destroyed)return;
        startupTitle.setText(title);startupBody.setText(description);
        spinner.setVisibility(failure?View.GONE:View.VISIBLE);retry.setVisibility(failure?View.VISIBLE:View.GONE);
        liteButton.setVisibility(engineAvailable&&desiredFull?View.VISIBLE:View.GONE);
        startup.setVisibility(View.VISIBLE);startup.bringToFront();
        if(web!=null&&failure)web.setVisibility(View.INVISIBLE);
    }

    @Override public void onBackPressed(){handleBack();}
    private void handleBack(){
        if(lite!=null){if(!lite.back())finish();return;}
        if(web==null||!trusted(web.getUrl())){finish();return;}
        WebView current=web;
        current.evaluateJavascript("(function(){try{return typeof window.OfflineBridgeBack==='function'&&!!window.OfflineBridgeBack();}catch(_){return false;}})()",value->{
            if(current==web&&!destroyed&&!"true".equals(value))finish();
        });
    }
    @Override protected void onStart(){
        super.onStart();started=true;BridgeEngine.setVisible(true);
        if(lite!=null)reconnectLite();else if(desiredFull){if(!webAttemptFailed)launch(false);}else launchNativeDefault();
    }
    @Override protected void onResume(){
        super.onResume();resumed=true;
        if(web!=null)web.onResume(); if(lite!=null)lite.resume();
        maybeShowShare();
    }
    @Override public void onConfigurationChanged(Configuration next){super.onConfigurationChanged(next);if(lite!=null)lite.reflow();root.requestApplyInsets();}
    @Override protected void onNewIntent(Intent intent){super.onNewIntent(intent);captureShare(intent);}
    @Override protected void onPause(){
        resumed=false;
        if(web!=null)web.onPause(); if(lite!=null)lite.pause();
        super.onPause();
    }
    @Override protected void onStop(){
        started=false;BridgeEngine.setVisible(false);
        super.onStop();
    }
    @Override protected void onDestroy(){
        destroyed=true;
        if(operationCancelled!=null)operationCancelled.set(true);
        if(nativeDialog!=null) { try {nativeDialog.dismiss();} catch(Exception ignored){} nativeDialog=null; }
        if(sharePrompt!=null){try{sharePrompt.dismiss();}catch(Exception ignored){}sharePrompt=null;}
        if(modeDialog!=null){try{modeDialog.dismiss();}catch(Exception ignored){}modeDialog=null;}
        pendingShare=null;
        finishChooser(null);
        cleanupCapture(false);
        if(pickerHold){pickerHold=false;BridgeEngine.release();}
        // An active storage worker owns its hold until its finally block.
        // Cancelling here cannot unlock a running mirror operation early.
        destroyWeb();destroyLite();
        // Do not discard a queued native operation before its cancellation
        // check/finally path releases the engine's operation hold.
        io.shutdown();
        super.onDestroy();
    }

    private void launch(boolean force){
        if(destroyed||!started||pendingLaunch||lite!=null)return;
        pendingLaunch=true;
        if(force||web==null) showStartup("Starting OfflineBridge","Opening your private local workspace…",false);
        BridgeEngine.ensure(this,(url,generation,error)->{
            pendingLaunch=false;
            if(destroyed||!started||lite!=null)return;
            if(error!=null||url==null){
                engineAvailable=false;
                webAttemptFailed=true;
                showStartup("Could not start","The local engine or Android KeyStore is unavailable. Your files and identity were not reset. Try again.",true);
                return;
            }
            String allowed=originOf(url);
            engineAvailable=allowed!=null;
            if(allowed==null){webAttemptFailed=true;showStartup("Connection blocked","The local engine returned an unexpected address.",true);return;}
            if(force||web==null||loadedGeneration!=generation||!allowed.equals(origin)){
                destroyWeb();
                saveModeState(InterfacePreference.fullAttempt(modeState()),false);
                origin=allowed;loadedGeneration=generation;
                createWeb();
                pageFailed=false;
                if(web!=null){
                    showStartup("Opening OfflineBridge","Loading the full workspace…",false);
                    web.setVisibility(View.VISIBLE);
                    WebView current=web;
                    webTimeout=()->{if(!destroyed&&current==web&&startup.getVisibility()==View.VISIBLE){
                        pageFailed=true;markWebFailed();
                        showStartup("Full workspace did not load","Android System WebView has not finished opening the interface. Retry, or use native transfer mode for essential file sharing.",true);
                    }};
                    BridgeEngine.MAIN.postDelayed(webTimeout,45000);
                    web.loadUrl(url);
                }
            }
            maybeShowShare();
        });
    }

    private void launchNativeDefault(){
        if(destroyed||!started||pendingLaunch||lite!=null)return;
        desiredFull=false;pendingLaunch=true;showStartup("Opening OfflineBridge","Unlocking your private local workspace…",false);
        BridgeEngine.ensure(this,(url,generation,error)->{
            pendingLaunch=false;if(destroyed||!started||lite!=null)return;
            engineAvailable=error==null&&url!=null&&originOf(url)!=null;
            if(!engineAvailable){showStartup("Could not start","The local engine or Android KeyStore is unavailable. Your files and identity were not reset. Try again.",true);return;}
            createLite();lite.connect(url,generation);
        });
    }
    private void createLite(){destroyWeb();startup.setVisibility(View.GONE);lite=new LiteDesk(this);root.addView(lite.view(),0,new FrameLayout.LayoutParams(-1,-1));}
    private void showLite(boolean remember){
        if(destroyed||!started||!engineAvailable||lite!=null)return;
        desiredFull=false;explicitFullChoice=false;webAttemptFailed=false;
        if(remember)saveModeState(InterfacePreference.chooseNative(modeState(),true),true);createLite();
        reconnectLite();
    }
    void reconnectLite(){
        if(destroyed||!started||lite==null||liteConnecting)return;
        liteConnecting=true;LiteDesk current=lite;
        BridgeEngine.ensure(this,(url,generation,error)->{
            liteConnecting=false;
            if(destroyed||lite!=current)return;
            if(error==null&&url!=null&&originOf(url)!=null){engineAvailable=true;current.connect(url,generation);maybeShowShare();}
            else {engineAvailable=false;toast("Local engine unavailable. Retry when ready.");}
        });
    }
    void openFullWorkspace(){
        if(destroyed||lite==null||modeDialog!=null)return;
        AlertDialog choice=new AlertDialog.Builder(this).setTitle("Open full workspace?").setMessage("The complete interface uses Android System WebView. Native mode remains available if it cannot render. Open once without changing startup preference, or remember full mode only after it opens successfully. Unsubmitted selections may be cleared; active transfers remain saved.")
                .setNegativeButton("Cancel",null).setNeutralButton("Open once",(d,w)->beginFullWorkspace(false)).setPositiveButton("Open & remember",(d,w)->beginFullWorkspace(true)).create();
        modeDialog=choice;choice.setOnDismissListener(d->{if(modeDialog==choice)modeDialog=null;});choice.show();
    }
    private void beginFullWorkspace(boolean remember){
        if(destroyed||lite==null)return;
        desiredFull=true;explicitFullChoice=remember;webAttemptFailed=false;saveModeState(InterfacePreference.fullAttempt(modeState()),false);
        destroyLite();refreshAfterError=false;rendererFailures=0;
        showStartup("Opening full workspace","Connecting to your local engine…",false);
        launch(true);
    }
    private void destroyLite(){
        if(lite!=null){LiteDesk old=lite;lite=null;old.destroy();root.removeView(old.view());}
    }
    void liteSessionReady(){maybeShowShare();}
    private InterfacePreference.State modeState(){try{return InterfacePreference.from(interfacePrefs.getString("preferred",InterfacePreference.NATIVE),interfacePrefs.getBoolean("fullFailed",false));}catch(ClassCastException invalid){return InterfacePreference.from(InterfacePreference.NATIVE,true);}}
    private void saveModeState(InterfacePreference.State state,boolean explicitChoice){SharedPreferences.Editor editor=interfacePrefs.edit().putBoolean("fullFailed",state.fullFailed);if(explicitChoice)editor.putString("preferred",state.preferred);editor.apply();}
    private void markWebFailed(){webAttemptFailed=true;saveModeState(InterfacePreference.fullAttempt(modeState()),false);}
    private void markWebReady(){
        if(!desiredFull||web==null||!trusted(web.getUrl())||pageFailed)return;
        webAttemptFailed=false;InterfacePreference.State previous=modeState();if(!explicitFullChoice&&!previous.fullFailed)return;
        saveModeState(InterfacePreference.fullReady(previous,explicitFullChoice),explicitFullChoice);explicitFullChoice=false;
    }
    JSONObject liteSafStatus(){return saf.status();}
    boolean canReadDocument(Uri uri){return validPicked(uri);}
    boolean canReadSharedDocument(Uri uri){
        if(uri==null||!"content".equals(uri.getScheme())||uri.getAuthority()==null||uri.getAuthority().isEmpty())return false;
        String authority=uri.getAuthority().toLowerCase(Locale.ROOT);if(authority.equals(CaptureProvider.AUTHORITY)||authority.endsWith("@"+CaptureProvider.AUTHORITY))return false;
        return checkUriPermission(uri,android.os.Process.myPid(),android.os.Process.myUid(),Intent.FLAG_GRANT_READ_URI_PERMISSION)==PackageManager.PERMISSION_GRANTED;
    }
    private void captureShare(Intent intent){
        if(intent==null||!(Intent.ACTION_SEND.equals(intent.getAction())||Intent.ACTION_SEND_MULTIPLE.equals(intent.getAction())))return;
        if((intent.getFlags()&Intent.FLAG_GRANT_READ_URI_PERMISSION)==0){toast("Only explicitly shared Android file documents are accepted.");return;}
        if(pendingShare!=null||sharePrompt!=null||modeDialog!=null||pickerHold||pendingNative!=null||chooser!=null||(lite!=null&&!lite.canReviewShare())){toast("Finish the current action, then share again.");return;}
        LinkedHashSet<Uri> selected=new LinkedHashSet<>();try{
            if(Intent.ACTION_SEND.equals(intent.getAction())){Object v=intent.getParcelableExtra(Intent.EXTRA_STREAM);if(v!=null){if(!(v instanceof Uri))throw new IllegalArgumentException();selected.add((Uri)v);}}
            else{ArrayList<?> values=intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM);if(values!=null){if(values.size()>MAX_PICK)throw new IllegalArgumentException();for(Object v:values){if(!(v instanceof Uri))throw new IllegalArgumentException();selected.add((Uri)v);}}}
            ClipData clip=intent.getClipData();if(clip!=null){if(clip.getItemCount()>MAX_PICK)throw new IllegalArgumentException();for(int i=0;i<clip.getItemCount();i++)if(clip.getItemAt(i).getUri()!=null)selected.add(clip.getItemAt(i).getUri());}
            if(selected.isEmpty()||selected.size()>MAX_PICK)throw new IllegalArgumentException();for(Uri uri:selected)if(!canReadSharedDocument(uri))throw new IllegalArgumentException();
        }catch(RuntimeException invalid){toast("No valid granted files to review. Select documents in Android and share them again.");return;}
        // No provider query, bytes or network action merely because a public share Intent arrived.
        pendingShare=selected.toArray(new Uri[0]);maybeShowShare();
    }
    private void maybeShowShare(){
        if(destroyed||!resumed||!started||!engineAvailable||pendingShare==null||sharePrompt!=null)return;
        if(lite!=null&&!lite.canReviewShare())return;
        if(modeDialog!=null||pickerHold||pendingNative!=null||chooser!=null){pendingShare=null;toast("Finish the current action, then share again.");return;}
        Uri[] selected=pendingShare;pendingShare=null;String body="Review "+selected.length+" shared file"+(selected.length==1?"":"s")+" in native transfer mode? Android gave temporary access. Nothing has been read or sent. Choose a trusted recipient and confirm Send separately.";
        if(lite==null)body+="\n\nThis will open native transfer mode. Any unsubmitted selection in the full workspace may be lost.";
        AlertDialog prompt=new AlertDialog.Builder(this).setTitle("Review shared files?").setMessage(body).setNegativeButton("Cancel",null).setPositiveButton("Review files",(d,w)->{if(lite==null)showLite(false);if(lite!=null)lite.queueSharedSelection(selected);}).create();sharePrompt=prompt;prompt.setOnDismissListener(d->{if(sharePrompt==prompt)sharePrompt=null;});prompt.show();
    }
    void pickLiteFiles(){
        if(lite==null||!resumed||pickerHold||pendingNative!=null){toast("Finish the current action first.");return;}
        Intent intent=new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
        intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE,true);intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        if(!startPicker(intent,PICK_LITE_FILES))toast("Android document picker is unavailable.");
    }
    boolean liteCanCapture(){return canCapture();}
    void pickLiteQR(boolean camera){
        if(lite==null||!resumed||pickerHold||pendingNative!=null||chooser!=null){toast("Finish the current action first.");return;}
        if(camera){if(!takePhoto(TAKE_LITE_QR))toast("No Android camera is available. Choose a QR image or paste instead.");return;}
        Intent intent=new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("image/*");intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE,false);intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        if(!startPicker(intent,PICK_LITE_QR))toast("Android image picker is unavailable.");
    }
    void runLiteNative(String action){
        if(lite==null||!resumed||pendingNative!=null||chooser!=null||pickerHold){toast("Finish the current Android action first.");return;}
        pendingNative="lite";pendingAction=action;pendingPort=null;
        dispatchNativeAction(action);
    }
    private void clearWebTimeout(){if(webTimeout!=null){BridgeEngine.MAIN.removeCallbacks(webTimeout);webTimeout=null;}}

    static String originOf(String value){
        try{
            URI u=new URI(value);
            if(!"http".equals(u.getScheme()) || !"127.0.0.1".equals(u.getHost())
                    || u.getRawUserInfo()!=null || u.getPort()<1 || u.getPort()>65535)
                return null;
            return "http://127.0.0.1:"+u.getPort();
        }catch(Exception e){return null;}
    }
    private boolean trusted(String value){String candidate=originOf(value);return candidate!=null&&candidate.equals(origin);}

    private void createWeb(){
        try{
            web=new WebView(this);
            web.setBackgroundColor(bgColor);
            web.setVisibility(View.VISIBLE);
            WebView.setWebContentsDebuggingEnabled(false);
            WebSettings s=web.getSettings();
            s.setJavaScriptEnabled(true);
            s.setDomStorageEnabled(true);
            s.setAllowFileAccess(false);
            s.setAllowContentAccess(false);
            s.setAllowFileAccessFromFileURLs(false);
            s.setAllowUniversalAccessFromFileURLs(false);
            s.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
            s.setSupportMultipleWindows(false);
            s.setJavaScriptCanOpenWindowsAutomatically(false);
            s.setGeolocationEnabled(false);
            s.setSaveFormData(false);
            s.setCacheMode(WebSettings.LOAD_NO_CACHE);
            s.setMediaPlaybackRequiresUserGesture(true);
            s.setSupportZoom(true);s.setBuiltInZoomControls(true);s.setDisplayZoomControls(false);
            if(Build.VERSION.SDK_INT>=26) s.setSafeBrowsingEnabled(false); // no external content is allowed
            if(Build.VERSION.SDK_INT>=26) web.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
            CookieManager.getInstance().setAcceptCookie(true);
            CookieManager.getInstance().setAcceptThirdPartyCookies(web,false);
            web.setWebViewClient(new LocalClient());
            web.setWebChromeClient(new LocalChrome());
            web.setDownloadListener((url,userAgent,contentDisposition,mimetype,contentLength)->
                    toast("Use Save received files in OfflineBridge to copy files to this device."));
            root.addView(web,0,new FrameLayout.LayoutParams(-1,-1));
        }catch(RuntimeException|LinkageError e){
            destroyWeb();
            markWebFailed();showStartup("WebView unavailable","Android System WebView could not open the full workspace. Native transfer mode remains available. Enable or update WebView, then retry if you choose.",true);
        }
    }

    private void destroyWeb(){
        clearWebTimeout();
        closePort();
        if(web!=null){
            WebView stale=web;web=null;
            try{stale.stopLoading();root.removeView(stale);stale.destroy();}catch(Exception ignored){}
        }
        origin=null;loadedGeneration=-1;
    }
    private void closePort(){
        if(nativePort!=null){try{nativePort.close();}catch(Exception ignored){}nativePort=null;}
    }

    private static WebResourceResponse blocked(){
        return new WebResourceResponse("text/plain","UTF-8",403,"Blocked",
                Collections.singletonMap("Cache-Control","no-store"),
                new ByteArrayInputStream("OfflineBridge blocks external content.".getBytes(StandardCharsets.UTF_8)));
    }

    private final class LocalClient extends WebViewClient{
        @Override public boolean shouldOverrideUrlLoading(WebView view,WebResourceRequest r){
            return !r.isForMainFrame() || !trusted(r.getUrl().toString());
        }
        @Override public boolean shouldOverrideUrlLoading(WebView view,String url){return !trusted(url);}
        @Override public WebResourceResponse shouldInterceptRequest(WebView view,WebResourceRequest r){
            String url=r.getUrl().toString();
            if(trusted(url))return null;
            if(!r.isForMainFrame() && ("data".equals(r.getUrl().getScheme())&&url.startsWith("data:image/")))return null;
            return blocked();
        }
        @Override public void onPageStarted(WebView view,String url,Bitmap icon){
            if(view==web&&trusted(url))android.util.Log.i("OfflineBridge","Local web navigation started");
        }
        @Override public void onPageFinished(WebView view,String url){
            if(view!=web||destroyed||pageFailed||!trusted(url))return;
            Uri parsed=Uri.parse(url);
            if(parsed.getQueryParameter("open")!=null)return;
            refreshAfterError=false;rendererFailures=0;clearWebTimeout();
            android.util.Log.i("OfflineBridge","Local web navigation finished");
            startup.setVisibility(View.GONE);view.setVisibility(View.VISIBLE);
            installBridge(view);
        }
        @Override public void onReceivedSslError(WebView view,SslErrorHandler handler,SslError error){handler.cancel();}
        @Override public void onReceivedError(WebView view,WebResourceRequest r,WebResourceError e){
            if(view==web && started && r.isForMainFrame()) {
                pageFailed=true;markWebFailed();clearWebTimeout();
                android.util.Log.w("OfflineBridge","Local web load error "+e.getErrorCode());
                showStartup("Local connection paused","Reopen OfflineBridge to reconnect to your local workspace.",true);
            }
        }
        @Override public void onReceivedHttpError(WebView view,WebResourceRequest r,WebResourceResponse response){
            if(view!=web||!started||!r.isForMainFrame())return;
            pageFailed=true;clearWebTimeout();
            android.util.Log.w("OfflineBridge","Local web HTTP error "+response.getStatusCode());
            if((response.getStatusCode()==401||response.getStatusCode()==403)&&!refreshAfterError){
                refreshAfterError=true;launch(true);
            } else {markWebFailed();showStartup("Local connection unavailable","The local workspace did not respond. Retry to reopen safely.",true);}
        }
        @Override public boolean onRenderProcessGone(WebView view,RenderProcessGoneDetail detail){
            if(view==web){
                android.util.Log.w("OfflineBridge","Android WebView renderer unavailable; crashed="+detail.didCrash());
                destroyWeb();rendererFailures++;markWebFailed();
                showStartup("WebView stopped","Android could not display the full workspace. Native transfer mode is available. Your transfers and private files remain saved. Retry only when ready.",true);
            }else{try{view.destroy();}catch(Exception ignored){}}
            return true;
        }
    }

    private final class LocalChrome extends WebChromeClient{
        @Override public void onPermissionRequest(PermissionRequest request){request.deny();}
        @Override public void onGeolocationPermissionsShowPrompt(String origin,GeolocationPermissions.Callback callback){
            callback.invoke(origin,false,false);
        }
        @Override public boolean onCreateWindow(WebView v,boolean dialog,boolean user,Message result){return false;}
        @Override public boolean onShowFileChooser(WebView view,ValueCallback<Uri[]> cb,FileChooserParams params){
            if(view!=web||!trusted(view.getUrl())||!resumed||pendingNative!=null||chooser!=null){
                cb.onReceiveValue(null);return true;
            }
            if(params.getMode()!=FileChooserParams.MODE_OPEN&&params.getMode()!=FileChooserParams.MODE_OPEN_MULTIPLE){
                cb.onReceiveValue(null);toast("Use the Android folder controls for folder selection.");return true;
            }
            chooser=cb;
            String[] accepts=params.getAcceptTypes();
            if(params.isCaptureEnabled()&&imagesOnly(accepts)&&takePhoto())return true;
            if(!pickDocuments(accepts,params.getMode()==FileChooserParams.MODE_OPEN_MULTIPLE)){
                finishChooser(null);toast("No system file picker was available.");
            }
            return true;
        }
    }

    private static boolean imagesOnly(String[] accepts){
        if(accepts==null||accepts.length==0)return false;
        for(String group:accepts)for(String item:group.split(",")){
            String t=item.trim().toLowerCase(Locale.ROOT);
            if(!t.startsWith("image/")&&!t.matches("\\.(jpg|jpeg|png|webp|gif|bmp|heic|heif)"))return false;
        }
        return true;
    }
    private static String[] mimeTypes(String[] raw){
        LinkedHashSet<String> mimes=new LinkedHashSet<>();
        if(raw!=null)for(String group:raw)for(String item:group.split(",")){
            String t=item.trim().toLowerCase(Locale.ROOT);
            if(t.startsWith("."))t=MimeTypeMap.getSingleton().getMimeTypeFromExtension(t.substring(1));
            if(t!=null&&t.matches("[a-z0-9!#$&^_.+*-]+/[a-z0-9!#$&^_.+*-]+"))mimes.add(t);
        }
        if(mimes.isEmpty())return new String[]{"*/*"};
        return mimes.toArray(new String[0]);
    }
    private boolean pickDocuments(String[] accepts,boolean multiple){
        Intent intent=new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE);
        String[] types=mimeTypes(accepts);intent.setType(types.length==1?types[0]:"*/*");
        if(types.length>1)intent.putExtra(Intent.EXTRA_MIME_TYPES,types);
        intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE,multiple);
        intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        return startPicker(intent,PICK_FILES);
    }
    private boolean canCapture(){
        try{return new Intent(MediaStore.ACTION_IMAGE_CAPTURE).resolveActivity(getPackageManager())!=null;}
        catch(RuntimeException e){return false;}
    }
    private boolean takePhoto(){return takePhoto(TAKE_QR);}
    private boolean takePhoto(int requestCode){
        if(!canCapture())return false;
        try{
            capture=CaptureProvider.create(this);
            Intent intent=new Intent(MediaStore.ACTION_IMAGE_CAPTURE);
            intent.putExtra(MediaStore.EXTRA_OUTPUT,capture.uri);
            intent.setClipData(ClipData.newRawUri("QR photo",capture.uri));
            intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION|Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
            if(startPicker(intent,requestCode))return true;
        }catch(Exception ignored){}
        cleanupCapture(false);return false;
    }
    private boolean startPicker(Intent intent,int requestCode){
        if(pickerHold)return false;
        pickerHold=true;BridgeEngine.hold();
        try{startActivityForResult(intent,requestCode);return true;}
        catch(RuntimeException e){pickerHold=false;BridgeEngine.release();return false;}
    }
    private void finishChooser(Uri[] value){
        if(chooser!=null){ValueCallback<Uri[]> callback=chooser;chooser=null;callback.onReceiveValue(value);}
    }
    private void cleanupCapture(boolean keep){
        if(capture==null)return;
        try{revokeUriPermission(capture.uri,Intent.FLAG_GRANT_READ_URI_PERMISSION|Intent.FLAG_GRANT_WRITE_URI_PERMISSION);}catch(Exception ignored){}
        if(!keep)capture.file.delete();
        capture=null;
    }
    private boolean validPicked(Uri uri){
        if(uri==null||!"content".equals(uri.getScheme())||uri.getAuthority()==null||
                uri.getAuthority().equals(CaptureProvider.AUTHORITY)||!DocumentsContract.isDocumentUri(this,uri))return false;
        return checkUriPermission(uri,android.os.Process.myPid(),android.os.Process.myUid(),
                Intent.FLAG_GRANT_READ_URI_PERMISSION)==PackageManager.PERMISSION_GRANTED;
    }
    private Uri[] pickedDocuments(int code,Intent data){
        if(code!=RESULT_OK||data==null)return null;
        LinkedHashSet<Uri> picked=new LinkedHashSet<>();
        ClipData clip=data.getClipData();
        if(clip!=null){
            if(clip.getItemCount()>MAX_PICK){toast("Select at most "+MAX_PICK+" files at once.");return null;}
            for(int i=0;i<clip.getItemCount();i++)picked.add(clip.getItemAt(i).getUri());
        }else if(data.getData()!=null)picked.add(data.getData());
        for(Uri uri:picked)if(!validPicked(uri)){toast("A selected item did not grant document access.");return null;}
        return picked.isEmpty()?null:picked.toArray(new Uri[0]);
    }
    @Override protected void onActivityResult(int request,int code,Intent data){
        super.onActivityResult(request,code,data);
        if(pickerHold){pickerHold=false;BridgeEngine.release();}
        switch(request){
            case PICK_FILES:
                finishChooser(pickedDocuments(code,data));return;
            case PICK_LITE_FILES:
                Uri[] selected=pickedDocuments(code,data);
                if(lite!=null)lite.receiveSelection(selected);return;
            case PICK_LITE_QR:
                Uri[] images=pickedDocuments(code,data);if(lite!=null&&images!=null){if(images.length!=1)toast("Select exactly one QR image.");else lite.receiveQr(images[0],null);}return;
            case TAKE_QR:
            case TAKE_LITE_QR:
                if(code==RESULT_OK&&capture!=null){
                    if(capture.file.length()==0&&data!=null&&data.getExtras()!=null){
                        Object thumb=data.getExtras().get("data");
                        if(thumb instanceof Bitmap)try(FileOutputStream out=new FileOutputStream(capture.file)){
                            ((Bitmap)thumb).compress(Bitmap.CompressFormat.JPEG,95,out);
                        }catch(Exception ignored){}
                    }
                    if(capture.file.length()>0&&capture.file.length()<=CaptureProvider.MAX_IMAGE){
                        Uri uri=capture.uri;java.io.File owned=capture.file;cleanupCapture(true);
                        if(request==TAKE_LITE_QR){if(lite!=null)lite.receiveQr(uri,owned);else owned.delete();}else finishChooser(new Uri[]{uri});return;
                    }
                    toast("The camera did not return a supported photo.");
                }
                cleanupCapture(false);if(request==TAKE_QR)finishChooser(null);return;
            case PICK_SYNC_FOLDER:
                if(code!=RESULT_OK||data==null||data.getData()==null){complete(false,"cancelled","No folder selected.",null);return;}
                Uri folder=data.getData();int flags=data.getFlags();
                doNative("Saving folder permission",(progress,cancel)->{
                    saf.bind(folder,flags);return result(true,"linked","Folder connected. Import to refresh the private mirror.",saf.status());
                });return;
            case PICK_INBOX_FOLDER:
                if(code!=RESULT_OK||data==null||data.getData()==null){complete(false,"cancelled","No folder selected.",null);return;}
                Uri destination=data.getData();
                if((data.getFlags()&(SafWorkspace.READ|SafWorkspace.WRITE))!=(SafWorkspace.READ|SafWorkspace.WRITE)){
                    complete(false,"permission","The selected folder did not grant read and write access.",null);return;
                }
                doNative("Saving received files",(progress,cancel)->copyResult(saf.exportInbox(destination,progress,cancel)));
                return;
            case PICK_HISTORY_FOLDER:
                if(code!=RESULT_OK||data==null||data.getData()==null){complete(false,"cancelled","No folder selected.",null);return;}
                Uri historyFolder=data.getData();
                if((data.getFlags()&(SafWorkspace.READ|SafWorkspace.WRITE))!=(SafWorkspace.READ|SafWorkspace.WRITE)){
                    complete(false,"permission","The selected folder did not grant read and write access.",null);return;
                }
                doNative("Saving previous mirror versions",(progress,cancel)->copyResult(saf.exportMirrorHistory(historyFolder,progress,cancel)));
                return;
            default:break;
        }
    }

    // Native message channel
    private void installBridge(WebView view){
        if(view!=web||!trusted(view.getUrl()))return;
        closePort();
        WebMessagePort[] ports=view.createWebMessageChannel();
        final WebMessagePort ours=ports[0];nativePort=ours;
        String nonce="offlinebridge-native-"+UUID.randomUUID();
        ours.setWebMessageCallback(new WebMessagePort.WebMessageCallback(){
            @Override public void onMessage(WebMessagePort port,WebMessage message){
                if(port!=nativePort||view!=web||!trusted(view.getUrl())||message==null)return;
                nativeRequest(message.getData());
            }
        });
        String quoted=JSONObject.quote(nonce);
        String js="(function(){const marker="+quoted+";function start(e){if(e.data!==marker||!e.ports||!e.ports[0])return;"
                +"window.removeEventListener('message',start);const p=e.ports[0],waiting=new Map();let n=0;"
                +"p.onmessage=function(e){try{const r=JSON.parse(e.data),cb=waiting.get(String(r.id));"
                +"if(cb){waiting.delete(String(r.id));cb(r);}}catch(_){}};p.start();"
                +"function ask(action){return new Promise(resolve=>{const id=String(++n);waiting.set(id,resolve);p.postMessage(JSON.stringify({id,action}));});}"
                +"const a={};['exportInbox','chooseSyncFolder','syncFolderStatus','importSyncFolder','exportSyncFolder','exportMirrorHistory','forgetSyncFolder','backgroundStatus','enableBackground','disableBackground','canCapturePhoto','openNativeMode'].forEach(k=>a[k]=()=>ask(k));"
                +"Object.defineProperty(window,'OfflineBridgeAndroid',{value:Object.freeze(a),configurable:true});"
                +"window.dispatchEvent(new Event('offlinebridge-native-ready'));}window.addEventListener('message',start);})();";
        view.evaluateJavascript(js,ignored->{
            if(view==web&&nativePort==ours&&trusted(view.getUrl())){
                try{view.postWebMessage(new WebMessage(nonce,new WebMessagePort[]{ports[1]}),Uri.parse(origin));}
                catch(RuntimeException ignored2){closePort();}
            }
        });
    }

    private static JSONObject result(boolean ok,String status,String message,JSONObject extras){
        JSONObject r=new JSONObject();
        try{
            if(extras!=null)for(Iterator<String> keys=extras.keys();keys.hasNext();){String k=keys.next();r.put(k,extras.get(k));}
            r.put("ok",ok);r.put("status",status);r.put("message",message);
        }catch(JSONException ignored){}
        return r;
    }
    private JSONObject copyResult(SafWorkspace.Results r){
        JSONObject details=new JSONObject();
        try{details.put("copied",r.copied);details.put("skipped",r.skipped);details.put("conflicts",r.conflicts);details.put("updated",r.updated);details.put("mirrorNewer",r.mirrorNewer);details.put("generatedSkipped",r.generatedSkipped);details.put("failed",r.failed);details.put("total",r.total);details.put("bytes",r.bytes);}catch(JSONException ignored){}
        return result(r.failed==0,r.failed==0?"complete":"partial",r.summary(),details);
    }
    private void send(String id,JSONObject response){
        if(nativePort==null)return;
        try{response.put("id",id);nativePort.postMessage(new WebMessage(response.toString()));}
        catch(Exception ignored){}
    }
    private void complete(boolean ok,String status,String message,JSONObject extras){
        String id=pendingNative; WebMessagePort requested=pendingPort;
        pendingNative=null;pendingAction=null;pendingPort=null;
        JSONObject response=result(ok,status,message,extras);
        if("lite".equals(id)&&lite!=null)lite.nativeResult(response);
        else if(id!=null&&requested==nativePort)send(id,response);
    }
    private void complete(JSONObject response){
        String id=pendingNative; WebMessagePort requested=pendingPort;
        pendingNative=null;pendingAction=null;pendingPort=null;
        if("lite".equals(id)&&lite!=null)lite.nativeResult(response);
        else if(id!=null&&requested==nativePort)send(id,response);
    }
    private void nativeRequest(String raw){
        if(raw==null||raw.length()>1024)return;
        String id,action;
        try{
            JSONObject r=new JSONObject(raw);id=r.optString("id","");action=r.optString("action","");
            if(!id.matches("[0-9]{1,12}"))return;
        }catch(JSONException e){return;}
        if("syncFolderStatus".equals(action)){markWebReady();send(id,result(true,"ready","",saf.status()));return;}
        if("backgroundStatus".equals(action)){markWebReady();send(id,backgroundResult());return;}
        if("canCapturePhoto".equals(action)){
            markWebReady();
            JSONObject e=new JSONObject();try{e.put("available",canCapture());}catch(JSONException ignored){}
            send(id,result(true,"ready","",e));return;
        }
        if(!resumed||pendingNative!=null||chooser!=null){
            send(id,result(false,"busy","Finish the current Android action first.",null));return;
        }
        pendingNative=id;pendingAction=action;pendingPort=nativePort;
        dispatchNativeAction(action);
    }
    private void dispatchNativeAction(String action){
        switch(action){
            case "openNativeMode":confirm("Use native transfer mode?","Switch to the native Android workspace and remember it as your preferred startup mode. Unsubmitted selections may be cleared; active transfers remain saved.","Use native mode",()->{complete(true,"ready","Opening native transfer mode.",null);showLite(true);});break;
            case "exportInbox":
                confirm("Save received files?",
                        "Choose a local folder to copy completed files from the private Inbox. Existing files will not be overwritten; different versions will be saved as separate copies.",
                        "Choose folder",()->chooseTree(PICK_INBOX_FOLDER));break;
            case "chooseSyncFolder":
                confirm("Connect a local folder?",
                        "Android grants access only to the folder you choose. OfflineBridge keeps a private mirror for peer synchronization. Import and save are explicit actions; files are not automatically overwritten or deleted. A previously connected mirror stays associated with its original folder.",
                        "Choose folder",()->chooseTree(PICK_SYNC_FOLDER));break;
            case "importSyncFolder":
                confirm("Refresh private mirror?",
                        "Refresh copies from your selected local folder. A one-sided Android edit can update the private mirror after retaining the old bytes; independent edits are kept as separate versions. External files are never overwritten. Imported files can be shared through a sync profile you approve.",
                        "Import",()->doNative("Refreshing mirror",(progress,cancel)->withMirrorLock(()->copyResult(saf.importMirror(progress,cancel)))));break;
            case "exportSyncFolder":
                confirm("Save private mirror?",
                        "Copy mirrored files back to the selected local folder. Identical files are skipped; changed files are saved as separate versions. No existing user file will be replaced.",
                        "Save copies",()->doNative("Saving mirror",(progress,cancel)->withMirrorLock(()->copyResult(saf.exportMirror(progress,cancel)))));break;
            case "exportMirrorHistory":
                confirm("Save previous mirror versions?",
                        "Choose a local destination for retained previous private mirror versions. Existing destination files are never overwritten. A folder separate from the linked sync folder is recommended.",
                        "Choose folder",()->chooseTree(PICK_HISTORY_FOLDER));break;
            case "forgetSyncFolder":
                confirm("Revoke folder access?",
                        "Android storage permission will be released. Private copies already imported remain. Remove the linked sync profile separately if you no longer want to share those copies.",
                        "Revoke",()->doNative("Revoking permission",(progress,cancel)->{
                            saf.forget();return result(true,"revoked","Folder access revoked. Private mirror copies retained.",saf.status());
                        }));break;
            case "enableBackground":
                confirm("Keep transfers running?",
                        "Enable a visible Android foreground service for local file transfers when you leave the app. Stop it from its notification or here. Android may pause or end background work; it never restarts after force-stop.",
                        "Enable",this::enableBackground);break;
            case "disableBackground":
                stopService(new Intent(this,BridgeService.class));BridgeEngine.setBackground(false);
                complete(backgroundResult());break;
            default:complete(false,"unsupported","This Android action is not supported.",null);
        }
    }
    private void chooseTree(int request){
        Intent intent=new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE);
        intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION|Intent.FLAG_GRANT_WRITE_URI_PERMISSION|
                Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION|Intent.FLAG_GRANT_PREFIX_URI_PERMISSION);
        if(!startPicker(intent,request))complete(false,"unavailable","The Android folder picker is unavailable.",null);
    }
    private void confirm(String title,String message,String positive,Runnable yes){
        AlertDialog d=new AlertDialog.Builder(this).setTitle(title).setMessage(message)
                .setNegativeButton("Cancel",(dialog,which)->complete(false,"cancelled","Cancelled.",null))
                .setPositiveButton(positive,(dialog,which)->yes.run())
                .setOnCancelListener(dialog->complete(false,"cancelled","Cancelled.",null)).create();
        nativeDialog=d;d.setOnDismissListener(dialog->{if(nativeDialog==d)nativeDialog=null;});d.show();
    }

    private interface LockedWork{JSONObject run()throws Exception;}
    private JSONObject withMirrorLock(LockedWork work)throws Exception{
        try { mobile.Mobile.beginMirrorOperation(); }
        catch(Exception e){return result(false,"busy","Peer synchronization is busy. Wait for it to finish, then try again.",null);}
        try{return work.run();}finally{mobile.Mobile.endMirrorOperation();}
    }
    private interface NativeWork{JSONObject run(SafWorkspace.Progress progress,AtomicBoolean cancel)throws Exception;}
    private void doNative(String title,NativeWork work){
        if(destroyed){complete(false,"cancelled","Android activity was closed.",null);return;}
        AtomicBoolean cancel=new AtomicBoolean();operationCancelled=cancel;operationHold=true;BridgeEngine.hold();
        LinearLayout box=new LinearLayout(this);box.setOrientation(LinearLayout.VERTICAL);box.setPadding(dp(24),dp(12),dp(24),dp(8));
        TextView phase=new TextView(this);phase.setText("Preparing…");phase.setTextSize(15);box.addView(phase,new LinearLayout.LayoutParams(-1,-2));
        ProgressBar bar=new ProgressBar(this,null,android.R.attr.progressBarStyleHorizontal);bar.setIndeterminate(true);
        LinearLayout.LayoutParams bp=new LinearLayout.LayoutParams(-1,dp(12));bp.topMargin=dp(16);box.addView(bar,bp);
        AlertDialog d=new AlertDialog.Builder(this).setTitle(title).setView(box).setCancelable(false).setNegativeButton("Cancel",null).create();
        nativeDialog=d;d.show();
        d.getButton(AlertDialog.BUTTON_NEGATIVE).setOnClickListener(v->{cancel.set(true);phase.setText("Stopping safely…");v.setEnabled(false);});
        io.execute(()->{
            JSONObject reply;
            try{
                SafeFiles.checkCancel(cancel);
                reply=work.run((p,done,total)->runOnUiThread(()->{
                    if(destroyed||cancel.get())return;
                    phase.setText(total>0?p+"\n"+done+" of "+total:p);
                    bar.setIndeterminate(total==0);if(total>0){bar.setMax(total);bar.setProgress(done);}
                }),cancel);
            }catch(java.io.InterruptedIOException e){reply=result(false,"cancelled","Stopped. Completed copies remain. If saving to a folder, a newly created incomplete copy may remain. Existing files were not replaced or deleted.",null);}
             catch(Exception e){
                // Only messages authored by our bounded SAF adapter are shown,
                // never raw ContentResolver/Keystore paths or provider traces.
                String message=e instanceof java.io.IOException && e.getMessage()!=null ?
                        e.getMessage():"Unable to complete this Android storage action. Check folder permission and available storage.";
                if(message.length()>240||message.contains("content://")||message.contains("/data/"))message="Android storage access failed. Check folder permission and available storage.";
                reply=result(false,"error",message,null);
            }
            final JSONObject done=reply;
            runOnUiThread(()->{
                if(operationHold){operationHold=false;BridgeEngine.release();}
                operationCancelled=null;
                if(destroyed)return;
                try{d.dismiss();}catch(Exception ignored){}
                if(nativeDialog==d)nativeDialog=null;
                complete(done);
            });
        });
    }

    private JSONObject backgroundResult(){
        JSONObject e=new JSONObject();try{e.put("enabled",BridgeEngine.isBackground());}catch(JSONException ignored){}
        return result(true,"ready",BridgeEngine.isBackground()?"Background mode is on.":"Without background mode, transfers pause when you leave the app.",e);
    }
    private void enableBackground(){
        if(BridgeEngine.isBackground()){complete(backgroundResult());return;}
        if(Build.VERSION.SDK_INT>=33&&checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED){
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},ASK_NOTIFICATION);return;
        }
        startBackground();
    }
    @Override public void onRequestPermissionsResult(int request,String[] permissions,int[] grants){
        super.onRequestPermissionsResult(request,permissions,grants);
        if(request==ASK_NOTIFICATION){
            if(grants.length>0&&grants[0]==PackageManager.PERMISSION_GRANTED)startBackground();
            else complete(false,"permission","Background mode requires a visible notification. Permission was not granted.",null);
        }
    }
    private void startBackground(){
        NotificationManager n=getSystemService(NotificationManager.class);
        if(!n.areNotificationsEnabled()){
            complete(false,"permission","Enable OfflineBridge notifications in Android settings first.",null);return;
        }
        NotificationChannel channel=n.getNotificationChannel("offlinebridge_transfers");
        if(channel!=null&&channel.getImportance()==NotificationManager.IMPORTANCE_NONE){
            complete(false,"permission","The transfer notification channel is disabled.",null);return;
        }
        try{
            startForegroundService(new Intent(this,BridgeService.class).setAction(BridgeService.ENABLE));
            BridgeEngine.MAIN.postDelayed(()->{
                if(pendingNative!=null&&"enableBackground".equals(pendingAction)){
                    if(BridgeEngine.isBackground())complete(backgroundResult());
                    else complete(false,"unavailable","Android did not permit background mode. Keep OfflineBridge open while transferring.",null);
                }
            },1000);
        }catch(RuntimeException e){complete(false,"unavailable","Android did not permit background mode.",null);}
    }
    private void toast(String message){if(!destroyed)Toast.makeText(this,message,Toast.LENGTH_SHORT).show();}
}
