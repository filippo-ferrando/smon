<p align="center">
  <img src="docs/assets/header.jpg" alt="smon" width="800">
</p>

<p align="center">
  <strong>A wireless-first second monitor for Wayland compositors.</strong><br>
  Turn the tablet, phone, laptop or TV next to you into a real extra display.
</p>

<p align="center">
  smon adds a virtual monitor to your Wayland desktop and streams it to the screen you
  already have nearby. Open a URL in a browser, or cast to a Miracast, AirPlay, Google Cast, DLNA or webOS
  receiver, and that device joins your desktop: drag windows onto it, play sound
  on it, and with <code>-input</code>, control it by touch and pen.
</p>

<p align="center">
  <a href="https://git.fferrando.cc/rdfilippo/smon/actions?workflow=ci.yml"><img alt="CI" src="https://git.fferrando.cc/rdfilippo/smon/actions/workflows/ci.yml/badge.svg?label=ci"></a>
  <a href="https://git.fferrando.cc/rdfilippo/smon/releases"><img alt="Release" src="https://img.shields.io/gitea/v/release/rdfilippo/smon?gitea_url=https%3A%2F%2Fgit.fferrando.cc&label=release&color=2ea043"></a>
  <a href="go.mod"><img alt="Go" src="https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white"></a>
  <img alt="Wayland" src="https://img.shields.io/badge/wayland-umbriel%20%7C%20Hyprland%20%7C%20Sway%20%7C%20labwc%20%7C%20KDE%20%7C%20GNOME-1d2840">
  <a href="LICENSE"><img alt="License: GPL-3.0-or-later" src="https://img.shields.io/badge/license-GPL--3.0--or--later-blue"></a>
</p>

<p align="center">
  <a href="#features">Features</a> ·
  <a href="#supported-platforms">Supported platforms</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#usage">Usage</a> ·
  <a href="#documentation">Documentation</a> ·
  <a href="#contributing">Contributing</a> ·
  <a href="#license">License</a>
</p>

---

## Features

- **Extend or mirror.** `extend` creates a new virtual output that behaves like any
  other monitor. `mirror` duplicates a screen you already have.
- **Any browser is a receiver.** Low-latency video over WebRTC to any device on your LAN, with
  no app to install: scan the QR code smon prints. The page is protected by an access token and
  reconnects on its own; with `-tls` it is served over HTTPS and can be installed as a
  fullscreen app.
- **Several monitors.** With `-monitors 3`, every tablet, phone or laptop that connects gets a
  monitor of its own, created on demand and removed when it leaves.
- **High-DPI and portrait.** `-scale 2` keeps text readable on a sharp tablet, and the monitor
  turns between landscape and portrait with the tablet or phone showing it (umbriel; Hyprland,
  Sway and labwc untested). `-portrait` starts it upright.
- **Native casting.** Miracast over Wi-Fi Direct, open AirPlay receivers (UxPlay, RPiPlay), and
  LG webOS TVs.
- **USB fallback.** No Wi-Fi? `smon usb` streams to an Android tablet over `adb`.
- **Audio.** A *Second Monitor (smon)* sound output appears while smon runs. Send any app to it
  and it plays on the receiver.
- **Touch, pen and keyboard.** With `-input`, touches drive the shared screen as a real
  touchscreen, and a stylus as a pen tablet with pressure, tilt and eraser (draw in Krita on
  your iPad). With `-keyboard`, type from the tablet's keyboard.
- **Fast by default.** smon benchmarks every encoder on your machine (VA-API on each GPU, and
  software) and picks the fastest. WebRTC viewers get adaptive bitrate and keyframes on demand.
  `-codec h265` or `av1` halves the bandwidth for the same quality. A stats overlay shows what
  the stream is doing.
- **Leaves nothing behind.** Outputs, layout overrides, input mappings and the sound device are
  all removed when smon exits. Your config files are never edited.

## Supported platforms

### Compositors

| Compositor | Status | Notes |
| --- | --- | --- |
| [umbriel](docs/compositors.md#umbriel) | Supported | Needs `xdg-desktop-portal-umbriel` |
| [Hyprland](docs/compositors.md#hyprland) | Supported | 0.42 or newer, needs `xdg-desktop-portal-hyprland` |
| [Sway](docs/compositors.md#sway) | Supported, untested on hardware | 1.8 or newer, needs `xdg-desktop-portal-wlr` (0.9+ recommended) |
| [labwc](docs/compositors.md#labwc) | Supported, untested on hardware | 0.7.1 or newer, needs `xdg-desktop-portal-wlr`, `wlr-randr` and a [one-time rc.xml setup](docs/compositors.md#setup-on-labwc) |
| [KDE Plasma](docs/compositors.md#kde-plasma) | Supported, untested on hardware | Plasma 6, needs `xdg-desktop-portal-kde`; 6.8+ to choose the size |
| [GNOME](docs/compositors.md#gnome) | Supported, untested on hardware | Needs `xdg-desktop-portal-gnome` |
| [X11](docs/compositors.md#x11) | Mirror; extend experimental; untested on hardware | Needs `xrandr`, `xinput` and `ximagesrc`; extend is best with a `VIRTUAL` head |
| Others | Planned | See [Adding a compositor](docs/architecture.md#adding-a-compositor) |

smon picks the compositor automatically. Use `-compositor umbriel|hyprland|sway|labwc|kde|gnome|x11` to override.

### Receivers

| Receiver | Command | Transport | Codecs | Audio | Touch, pen, keyboard |
| --- | --- | --- | --- | --- | --- |
| Any browser on the LAN | `smon web` | WebRTC (HTTPS with `-tls`) | H.264, H.265, AV1 | Opus | Yes |
| Android over USB | `smon usb` | WebSocket over `adb reverse` | H.264, H.265, AV1 | Opus | Yes |
| Miracast sinks | `smon cast miracast:…` | Wi-Fi Direct, MPEG-TS/RTP | H.264 | AAC | Yes, if the TV sends input back (UIBC) |
| Open AirPlay receivers | `smon cast airplay:…` | AirPlay mirroring | H.264 | No | No |
| LG webOS TVs | `smon cast webos:…` | TV browser on the WebRTC page | H.264 | Opus | No |
| Samsung Tizen TVs | `smon cast samsung:…` | TV browser on the WebRTC page | H.264 | Opus | No |
| Fire TV, Android TV (network adb) | `smon cast adb:…` | Device browser on the WebRTC page | H.264 | Opus | No |
| DLNA/UPnP TVs | `smon cast dlna:…` | MPEG-TS over HTTP | H.264 | AAC | No |
| Chromecast, Google TV | `smon cast chromecast:…` | HLS (Default Media Receiver) | H.264 | AAC | No |
| Roku | `smon cast roku:…` | HLS (Play on Roku) | H.264 | AAC | No |
| OBS, VLC, ffplay, media servers | `smon cast srt://…` / `rtsp://…` / `rtmp://…` | SRT (MPEG-TS), RTSP push, RTMP | H.264 (+H.265 on SRT and RTSP, +AV1 on RTSP) | AAC | No |

## Quick start

On Arch Linux and derivatives, install the core dependencies:

```sh
sudo pacman -S --needed go gcc pkgconf pipewire wireplumber pipewire-pulse libpulse \
    gstreamer gst-plugins-base gst-plugins-good gst-plugins-bad-libs \
    gst-plugin-pipewire gst-plugin-va gst-plugins-ugly gst-libav
```

Add the screencast portal for your compositor (`xdg-desktop-portal-umbriel`,
`xdg-desktop-portal-hyprland`, `xdg-desktop-portal-wlr` for Sway and labwc, or `xdg-desktop-portal-kde`). Other distributions and optional extras are covered in
[Installation](docs/installation.md).

Then build and run it:

```sh
git clone <repository-url> smon
cd smon
make build
./bin/smon web
```

smon prints a URL with an access token, and a QR code for it. Scan it or open the URL on the
other device. The first run shows
your compositor's screen-share picker: pick **SMON-1** (on Sway, the new `HEADLESS-<n>`
output; on KDE and GNOME, allow the new virtual display). smon saves that choice, so later
runs skip the picker.

> **Note:** the web viewer uses UDP and TCP on the `-addr` port (default `8080`). If a firewall is
> running, open that port. See [Firewall](docs/receivers.md#firewall).

## Usage

```text
smon web  [flags]           stream to a browser (WebRTC)
smon usb  [flags]           stream to an Android tablet over USB (adb)
smon list [-json]           find every receiver in reach, lowest latency first, with the command for each
smon doctor [-json]         check what works on this machine, and how to fix the rest
smon cast [flags] <target>  cast to miracast:<name|mac>, airplay:<name|host:port>, webos:<tv-ip>,
                            samsung:<tv-ip>, adb:<ip[:port]>, dlna:<name|ip>,
                            chromecast:<name|ip>, roku:<ip>,
                            or an srt://, rtsp:// or rtmp:// URL
```

| Flag | Default | Description |
| --- | --- | --- |
| `-mode extend\|mirror` | `extend` | New virtual monitor, or duplicate an existing screen |
| `-w`, `-h` | auto | Output size (`-h` is height, not help). Default: `web`/`usb` in extend mode follow the viewer's screen (up to 2560 px), Miracast takes the TV's best mode, others 1920x1080 |
| `-fps` | auto | Frame rate. Default: 60 when the encoder has time to spare (≤ 8 ms a frame), else 30 |
| `-kbps` | auto | Video bitrate ceiling. Default: from size, frame rate and codec (8 Mbps at 1080p30 H.264) |
| `-pos right\|left\|above\|below` | layout | Initial placement of the virtual output |
| `-addr` | `:8080` | Listen address, TCP and UDP (`usb` uses only the port) |
| `-scale` | auto | Output scale. Default: `web`/`usb` pick it from the viewer's pixel density, keeping at least 1280 logical pixels |
| `-portrait` | off | Upright monitor (swaps `-w` and `-h`) |
| `-rotate` | on | `web` and `usb`: the monitor turns with the device showing it |
| `-monitors` | `1` | `web` only: up to this many monitors, one per device that connects |
| `-codec h264\|h265\|av1` | `h264` | Video codec; H.265 and AV1 need less bandwidth |
| `-input` | off | `web` and `usb` only: viewer touches and pen control the shared screen |
| `-keyboard` | off | `web` and `usb` only: viewers can type into the desktop |
| `-tls` | off | `web`: serve the viewer over HTTPS (install smon's certificate on the device first) |
| `-new-token` | off | Replace the saved access token (old links stop working) |
| `-audio` | `true` | Add the *Second Monitor (smon)* sound output |
| `-aosp` | off | `cast miracast:` only: fix for Android-based sinks (TV boxes, projectors) that connect but stay black |
| `-compositor umbriel\|hyprland\|sway\|labwc\|kde\|gnome\|x11` | detected | Force a compositor backend |

Some examples:

```sh
smon web -input                       # tablet as a touchscreen (and pen) second monitor
smon web -input -keyboard -scale 2    # high-DPI tablet with a keyboard cover
smon web -monitors 3                  # a monitor for each device that connects
smon web -codec h265                  # less bandwidth on a busy Wi-Fi
smon web -mode mirror                 # duplicate a screen in the browser
smon usb -input                       # Android tablet over USB, with touch
smon list                             # every receiver in reach, with the command to use it
smon doctor                           # what works here, and how to fix the rest
smon cast miracast:"Living Room TV"   # cast to a Miracast sink
smon cast webos:192.168.1.50          # LG TV: press Allow on the TV the first time
smon cast srt://:9000                 # then: ffplay srt://<this-host>:9000
smon web -w 2560 -h 1600 -fps 60 -pos left
```

All commands, environment variables and files are in the [Usage guide](docs/usage.md).

### Tray

`smon-tray` runs smon from the system tray, no terminal needed (umbriel with Noctalia, KDE,
Hyprland or Sway with a bar that has a tray, GNOME with the AppIndicator extension):

- **Share to a browser** or **over USB**, or **Cast to** any receiver `smon list` finds.
- When the monitor is ready, a notification shows the URL and its QR code (**Copy URL**,
  **Show QR code**); **Watching** lists the devices connected.
- **Settings** (mode, monitors, size, frame rate, scale, position, codec, input, sound, HTTPS,
  the Android sink fix) apply at once; anything left on *Automatic* is smon's own choice.
- **Run diagnostics** (`smon doctor`), **Show log**, **Start at login**.

## Documentation

| Guide | Contents |
| --- | --- |
| [Installation](docs/installation.md) | Requirements, packages, building, `/dev/uinput` access |
| [Usage](docs/usage.md) | Commands, flags, extend and mirror modes, environment variables, state files |
| [Receivers](docs/receivers.md) | Browser, HTTPS and app install, USB, Miracast, AirPlay and webOS setup; firewall rules |
| [Compositors](docs/compositors.md) | How smon behaves on umbriel, Hyprland, Sway, labwc, KDE Plasma and GNOME |
| [Audio](docs/audio.md) | The *Second Monitor (smon)* sound output |
| [Touch, pen and keyboard](docs/touch-input.md) | Using the tablet as a touchscreen, pen tablet and keyboard, and security notes |
| [Performance and limitations](docs/limitations.md) | Encoder choice, bitrate adaptation, known limits |
| [Troubleshooting](docs/troubleshooting.md) | Common problems and how to fix them |
| [Architecture](docs/architecture.md) | Code layout, data flow, adding a compositor backend or a codec |

## Roadmap

- [x] umbriel
- [x] Hyprland
- [x] Sway
- [x] labwc
- [x] KDE Plasma 6
- [x] GNOME
- [ ] More Wayland compositors (niri, river, Wayfire, …)

Want smon on your compositor? Each backend is a small Go type. See
[Adding a compositor](docs/architecture.md#adding-a-compositor).

## Contributing

Contributions are welcome: bug reports, compositor backends, receiver support, docs.
Read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

```sh
make            # fmt-check, vet, lint, short tests, then build
make test       # full test suite, including the real-encoder tests (needs GStreamer)
```

## License

smon is free software, released under the [GNU General Public License v3.0 or later](LICENSE).

`internal/cast/playfair/` is vendored from [UxPlay](https://github.com/FDH2/UxPlay) (GPL-3.0).
