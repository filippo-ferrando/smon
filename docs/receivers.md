# Receivers

smon can stream to eleven kinds of receiver. The browser viewer is the most capable (audio,
touch, adaptive bitrate). The others cover devices where a browser is not practical.

- [Browser (WebRTC)](#browser-webrtc)
- [HTTPS and the certificate](#https-and-the-certificate)
- [Installing the viewer as an app](#installing-the-viewer-as-an-app)
- [USB (Android)](#usb-android)
- [Miracast](#miracast)
- [AirPlay](#airplay)
- [LG webOS](#lg-webos)
- [Samsung Tizen](#samsung-tizen)
- [Fire TV and Android TV](#fire-tv-and-android-tv)
- [DLNA/UPnP](#dlnaupnp)
- [Google Cast](#google-cast)
- [Roku](#roku)
- [SRT, RTSP and RTMP](#srt-rtsp-and-rtmp)
- [Firewall](#firewall)

## Browser (WebRTC)

```sh
smon web [-addr :8080] [-input] [-keyboard]
```

smon prints one URL per network address, each with an access token (`/?t=…`), and the first
one as a QR code: scan it with the tablet's camera. Open it in any modern browser on the same
network. Video is H.264 (or [H.265 or AV1](usage.md#codecs)) over WebRTC and audio is Opus.

- The token is the only thing protecting the page. It is saved in `~/.config/smon/token` and
  stays the same between runs, so a bookmarked or installed viewer keeps working. Anyone who
  ever had the URL can connect until you run smon with `-new-token`. Share it only with devices
  you trust, especially with `-input` or `-keyboard`.
- If smon stops or the network drops, the page shows *reconnecting…* and comes back on its
  own when smon is reachable again.
- The **i** button in the corner shows stream stats: encoder, bitrate, frame rate, round trip,
  loss. The button bar appears for a few seconds after each touch.
- Browsers keep the page silent until you interact with it, so **tap the page once** for sound.
  A "tap for sound" hint shows until you do.
- Use the corner button for fullscreen. It appears for a few seconds after each touch.
- HTTP and the WebRTC media share one port number, on TCP and UDP. See [Firewall](#firewall).

## HTTPS and the certificate

By default `smon web` serves plain HTTP, which every browser opens straight from the QR code.
`-tls` serves HTTPS instead, which browsers need for three things: installing the viewer as an
app, keeping the screen awake, and keeping the token and keystrokes off the network in clear.

The certificate comes from a small certificate authority smon creates on first use, in
`~/.config/smon/tls/`. It can only vouch for local addresses and names (private IP ranges,
`localhost`, `.local`, `.lan`, `home.arpa` and this machine's name), never for a public site.
**Install it on each device once**: browsers only half-accept a certificate you click through
the warning for. Some show the page and then block everything it does, so it stays blank.

- **To trust smon**, open `https://<address>:<port>/ca.crt` on the device (smon prints
  the link) and install it:
  - **Android:** *Settings → Security → Encryption & credentials → Install a certificate → CA
    certificate*, then pick the downloaded `smon-ca.crt`. The menu path varies by vendor.
  - **iPad/iPhone:** open the link in Safari and allow the profile download, install it in
    *Settings → General → VPN & Device Management*, then turn it on in *Settings → General →
    About → Certificate Trust Settings*.

  The warning is then gone for good, and the page can be installed as an app. (This is how
  browsers treat a locally installed authority; it has not yet been checked on every
  browser, so reports are welcome.) When your LAN
  address changes, smon issues a new server certificate from the same authority, so devices
  stay trusted.

Over USB (`smon usb`) and on webOS TVs smon keeps plain HTTP: `localhost` is already trusted,
and a TV browser can't accept a certificate warning.

## Installing the viewer as an app

Once the device trusts smon's certificate, the browser should offer to install the viewer (an
install button appears in the button bar when Chrome offers it; on iOS use *Share → Add to Home
Screen*). If the page can't register its offline helper, it shows a hint about the certificate.
The app opens fullscreen, keeps the screen awake, and when smon is not running it waits on a
"reconnecting…" screen instead of an error page. Its link carries the saved token; after
`-new-token`, install it again from the new URL.

## USB (Android)

```sh
smon usb [-addr :8080] [-input] [-keyboard]
```

1. On the tablet, enable *Developer options → USB debugging*, plug it in and accept the prompt.
2. Run `smon usb` (add `-input` for touch). smon runs `adb reverse` on the port and opens
   `http://localhost:<port>/` in the tablet's default browser. Chrome is recommended.

`adb reverse` carries only TCP, so over USB the page skips WebRTC. It receives the video over a
WebSocket and decodes it with WebCodecs, which works because `localhost` is a secure context.
Audio is Opus over the same WebSocket, also decoded with WebCodecs.

smon listens only on 127.0.0.1 in this mode, so it needs no firewall rule. On exit it removes
the reverse mapping. With several devices attached, pick one with `ANDROID_SERIAL=<serial>`.

**Fallback for any tablet:** turn on *USB tethering* on the tablet and run plain `smon web`.
smon prints a URL for the tethering interface too.

## Miracast

```sh
smon list                          # find sinks
smon cast miracast:<name|mac>
```

smon drives Wi-Fi Direct through NetworkManager, so you need a Wi-Fi card that exposes a
`wifi-p2p` device, and `dnsmasq` for the case where smon becomes the group owner.

- smon picks the sink's mode closest to the monitor (720p, 1080p and 1920x1200, at 30 or 60
  fps, within the sink's H.264 level), and in extend mode resizes the monitor to it, so frames go
  out 1:1 without scaling.
- Sinks that wait for the source to call (Samsung 2024+, some LG) are dialled after 4 s.
- **Android TV boxes and projectors** that connect but show a black screen: add `-aosp`
  (`smon cast -aosp miracast:<name>`). Android's WFD sink ignores tables with version 0, which
  is all GStreamer writes, so smon moves the PMT to 0x0100 and rewrites PAT and PMT as
  version 1 on their way out.
- With firewalld, the Wi-Fi Direct link is put in the `trusted` zone while it lasts; with ufw,
  run `sudo ufw allow 7236/tcp` (and `7239/tcp` for the TV's input). `smon doctor` checks the
  rest of the setup.
- **Input from the TV:** with `-input` (touch, pointer) and `-keyboard`, a TV or projector that
  supports the WFD input back channel (UIBC) drives the desktop like a browser viewer does:
  `smon cast -input -keyboard miracast:<name>`. smon offers only what the TV lists, and says so
  when it lists nothing. Keys arrive as characters and are typed on a US layout; scroll, zoom and
  rotate gestures are ignored.
- Miracast is H.264 only: `-codec` must stay `h264`.
- Audio is AAC inside the MPEG-TS, sent when the sink advertises AAC and audio is on.
- The sink connects back to smon on **TCP 7236**. Open it in your firewall.

## AirPlay

```sh
smon list                          # find receivers (needs avahi-daemon)
smon cast airplay:<name|host:port>
```

AirPlay works only with **open receivers** such as [UxPlay](https://github.com/FDH2/UxPlay) and
RPiPlay. Licensed AirPlay 2 receivers (Apple TV, LG and Samsung TVs) require HomeKit pairing
and real FairPlay, and reject smon at pair-setup with a 403.

AirPlay mirroring is H.264 only, and carries no audio, because AirPlay audio is a separate encrypted stream that
smon does not implement. The receiver also sends NTP to a random UDP port on your machine.
See [Firewall](#firewall).

## LG webOS

```sh
smon cast webos:<tv-ip>
```

smon pairs with the TV and opens the TV's own browser on the WebRTC viewer page. The first time,
press **Allow** on the TV. The pairing key is stored in `~/.config/smon/webos-<ip>.key`.

- If the TV refuses the connection, enable *Settings → General → Devices → External Devices →
  TV On With Mobile / LG Connect Apps*.
- Press **OK** on the remote to start sound (the browser's interaction requirement).
- The webOS viewer is always view-only. `-input` is not available.
- The TV browser gets plain HTTP, and may not decode `-codec h265` or `av1`.
- It uses the `-addr` port like `smon web`. See [Firewall](#firewall).

## Samsung Tizen

```sh
smon cast samsung:<tv-ip>
```

smon opens the TV's own browser on the WebRTC viewer page through the remote-control API
(port 8002, TVs from 2016 on). The first time, allow smon on the TV. The token is stored in
`~/.config/smon/samsung-<ip>.token`.

- If the TV refuses, check *Settings → General → External Device Manager → Device Connection
  Manager* (access notification on, smon not denied).
- Untested on real hardware so far: reports are welcome. Older Tizen browsers may lack WebRTC.
- Like webOS: view-only, plain HTTP, the `-addr` port, H.264 recommended.

## Fire TV and Android TV

```sh
smon cast adb:<ip>            # port 5555
smon cast adb:<ip>:<port>
```

smon connects with network adb and opens the viewer page in the device's default browser
(Silk on Fire TV). Turn on *Developer options → ADB debugging* (Fire TV) or *Network debugging*
(Android TV), and accept the prompt on the screen the first time, then run smon again.

- The device needs a browser. Google TV has none by default; install one first.
- Like webOS: view-only, plain HTTP, the `-addr` port.

## DLNA/UPnP

```sh
smon list                         # dlna:<name> entries
smon cast dlna:<name|ip>
```

Most smart TVs (Samsung, Sony, Philips, Panasonic…) are DLNA renderers. smon serves the
display as a live MPEG-TS over HTTP on the `-addr` port and tells the TV to play it.

- TVs buffer such streams: expect 2 to 5 seconds of latency. Use it for video and slides, not
  as a desktop.
- H.264 and AAC only. The stream URL has a random path, valid for this run.
- Ctrl-C stops playback on the TV.
- Untested on real hardware so far. Renderers vary a lot: reports are welcome.

## Google Cast

```sh
smon list                         # chromecast:<name> entries (needs avahi-daemon)
smon cast chromecast:<name|ip>
```

smon starts Google's Default Media Receiver on the Chromecast, Google TV or Cast-enabled TV and
plays an HLS stream that smon serves on the `-addr` port.

- HLS uses 1-second segments: expect 3 to 6 seconds of latency.
- H.264 and AAC only.
- Ctrl-C stops the receiver app.
- Untested on real hardware so far: reports are welcome.

## Roku

```sh
smon cast roku:<ip>
```

Roku has no browser, so smon sends the same HLS stream as for Google Cast to Roku's built-in
*Play on Roku* player, through the ECP API on port 8060.

- If the Roku refuses, set *Settings → System → Advanced system settings → Control by mobile
  apps → Network access* to *Default* or *Permissive*.
- 3 to 6 seconds of latency; H.264 and AAC only. Ctrl-C returns the Roku to its home screen.
- Untested on real hardware so far: reports are welcome.

## SRT, RTSP and RTMP

```sh
smon cast srt://:9000                    # listen: players connect to smon
smon cast srt://192.168.1.20:9000        # call a listening player or server
smon cast rtsp://server:8554/smon        # publish to an RTSP server (MediaMTX, …)
smon cast rtmp://server/live/<key>       # publish to an RTMP server or service
```

The URL goes to GStreamer unchanged, so its options work too (for example
`srt://:9000?passphrase=…`). These targets reach OBS, VLC, ffplay, media servers and streaming
services.

- `srt://:<port>` with no host makes smon the listener: open `srt://<this-host>:<port>` in the
  player. Add `?mode=…` to choose the mode yourself.
- Codecs: SRT carries H.264 and H.265, RTSP all three, RTMP H.264 only.
- Audio is AAC. The GOP is 1 second, because players can't ask for a keyframe.
- Elements: `srtsink` and `rtmp2sink` come from gst-plugins-bad, `rtspclientsink` from
  gst-rtsp-server (`gst-rtsp-server` on Arch).

## Firewall

| Receiver | What to allow |
| --- | --- |
| Browser, webOS, Samsung, adb | The `-addr` port (default 8080), **TCP and UDP**. HTTP and WebRTC media share that port number. |
| USB | Nothing, smon listens on 127.0.0.1 only. |
| Miracast | **TCP 7236** (the sink connects to smon). |
| AirPlay | NTP from the receiver to a random UDP port. Allow that, or allow the receiver's IP. |
| DLNA, Google Cast, Roku | The `-addr` port, **TCP** (the TV fetches the stream from smon). |
| SRT listener (`srt://:<port>`) | That port, **UDP**. Caller mode, RTSP and RTMP connect out and need nothing. |

With ufw, for example:

```sh
sudo ufw allow 8080              # web, TV browsers, DLNA, Cast, Roku
sudo ufw allow 7236/tcp          # Miracast
sudo ufw allow 7239/tcp          # Miracast input from the TV (-input, -keyboard)
sudo ufw allow from <receiver-ip> # AirPlay
```
