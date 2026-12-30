# Android candidate R1 — rejected by actual runtime test

Candidate version 1.0.0-rc.1-androidtest, APK SHA-256 recorded in
`candidate-apk-sha256.txt`. Signed v2/v3; arm64-v8a and x86_64; 16 KiB
ZIP and ELF alignment verified. Resource compile and Java/gomobile build passed.

On the isolated x86_64 AOSP API 34 software emulator (no KVM), boot completed
in 233.642 s. ADB installed the actual product APK successfully. Android reported
a launched MainActivity, but the screenshot `android-candidate-start.png`
showed the system launcher, and resumed-activity evidence confirmed launcher.
The crash buffer showed an actual product failure, not merely emulator noise:

    java.lang.RuntimeException: Unable to start activity MainActivity
    Caused by: java.lang.NullPointerException:
      Attempt to invoke DecorView.getWindowInsetsController() on a null object
      at com.android.internal.policy.PhoneWindow.getInsetsController
      at org.offlinebridge.app.MainActivity.configureWindow
      at org.offlinebridge.app.MainActivity.onCreate

R1 is rejected; no claim of WebView, pairing, Android KeyStore or SAF runtime pass.
Fix: explicitly create/get the DecorView, then apply the insets controller
appearance in its attached/post callback. Build and install R2 separately;
source/QA versions must not be confused.
