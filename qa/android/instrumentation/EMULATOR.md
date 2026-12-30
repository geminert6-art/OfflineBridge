# Disposable Android emulator reference

Official Linux x86_64 Android Emulator 37.4.5.0 (build 17302827) and AOSP API 34 default x86_64 image revision 4. The same exact Google archives were restored after the previous executor reset:

| Archive | Bytes | Published SHA-1 | Locally verified SHA-256 |
|---|---:|---|---|
| `https://dl.google.com/android/repository/emulator-linux_x64-17302827.zip` | 353694848 | `353722f5ea175d007df3dab42df06b362f51bead` | `8dc2bcac4b39dc9b20b6245e0e427975fc33b6053580d7752c1353fa90c73d23` |
| `https://dl.google.com/android/repository/sys-img/android/x86_64-34_r04.zip` | 720747116 | `5f6a249f9bc3b1b4c459b13ce2eb646c9680bed1` | `b57f6386af25b0fe5488e77196b43c03778c6760e6f4311611d090391b9cb2b3` |

The hosted reference had no KVM; use TCG (`ANDROID_I_WANT_MY_TCG=yes`, `-accel off`), 2 virtual cores, 2 GiB guest RAM, private AVD and ADB server, and a disposable empty guest without personal accounts. `-gpu swiftshader -feature -Vulkan -no-window -no-audio -no-metrics -no-snapshot -no-boot-anim` were used historically. Virtual network testing uses emulator host address 10.0.2.2 and a temporary adb TCP forward for the actual pinned peer listener; it does not represent physical Wi-Fi. Do not run the synthetic scripts on a physical device or user data. Neither emulator nor test APK/signing key ships with the product.
