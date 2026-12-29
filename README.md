# <img src="docs/images/icon.svg" width="32" height="32" align="absmiddle" alt="" /> TailWatch

A small Wear OS app that makes the watch's ADB reachable over your [Tailscale](https://tailscale.com/) tailnet.

TailWatch runs Tailscale's userspace `tsnet` inside the app and forwards tailnet TCP port 5555 to the watch's local `adbd`. It needs no VPN permission or root, so it also works on watches that cannot run VPN-based Tailscale clients, such as Pixel Watch.

<p align="center">
  <img src="docs/images/running-top.png" width="200" alt="Running: hostname, tailnet and address" />
  &nbsp;&nbsp;
  <img src="docs/images/running-clients.png" width="200" alt="Traffic and connected clients" />
  &nbsp;&nbsp;
  <img src="docs/images/watchface.png" width="200" alt="Watch face with Ongoing Activity badge" />
</p>

## Requirements

- Wear OS 3 or later (API 30+). The default build is `armeabi-v7a` only; for 64-bit-only watches, add `arm64-v8a` to `abiFilters` and `android/arm64` to the gomobile `-target` in `android/app/build.gradle.kts`.
- `adbd` in TCP mode on port 5555. The watch resets this on reboot, so run `adb tcpip 5555` again after each reboot.
- To build: Go 1.27+, JDK 21, Android SDK Platform 37.2 and any Android NDK. gomobile uses `ANDROID_NDK_HOME` if set, otherwise the newest compatible NDK in the SDK.

## Build and install

```sh
cd android
./gradlew assembleRelease
adb install -r app/build/outputs/apk/release/app-release.apk
```

The Gradle build compiles the Go code into an AAR with `gomobile bind` first, so it also works from Android Studio.

The APK is signed with your local debug keystore (`~/.android/debug.keystore`). An APK built on another machine has a different signature and cannot update an existing install, and uninstalling also removes the watch's tailnet login.

## Usage

1. Over a local ADB connection (USB or Wireless debugging), switch `adbd` to TCP:

   ```sh
   adb tcpip 5555
   ```

2. Sign in to your tailnet. Either tap **Start** and open the login URL shown on the watch, or, with TailWatch open on the watch, send an auth key:

   ```sh
   adb shell am broadcast \
     -a io.github.geniusjunp.tailwatch.PROVISION \
     -n io.github.geniusjunp.tailwatch/.ProvisionReceiver \
     --es authkey "tskey-auth-..."
   ```

   Add `--es hostname my-watch` to choose the tailnet hostname; by default it is derived from the device model.

3. When the watch shows **Running**, connect from any machine on your tailnet:

   ```sh
   adb connect <watch-tailscale-ip>:5555
   ```

Each computer still has to be authorized on the watch's ADB prompt as usual. To limit who can reach the watch, allow only TCP 5555 to it in your tailnet ACLs.

## License

[MIT](LICENSE). Attributions for the Android robot and Material Symbols used in the icons are in [NOTICE](NOTICE).
