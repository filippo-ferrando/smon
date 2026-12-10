# Changelog

Built from commit subjects by `scripts/changelog.sh`.

## v0.1.5 (2026-12-10)

### Features

- smon-tray system tray app (19a4e83)
- X11 backend, mirror and experimental extend (1b809a9)
- touch and keyboard from Miracast TVs (UIBC) (8425a1f)
- -aosp fix for Android-based Miracast sinks (4a1e8f1)
- smon doctor, smarter smon list, automatic settings (91ffe70)
- Miracast sink compatibility fixes (b66dd45)
- SRT/RTSP/RTMP, Samsung, adb, DLNA, Google Cast and Roku targets (a0c7332)
- added labwc (2095173)
- improved logging (6d87b39)

### Fixes

- remove from renovate github bounded action (68a18fc)
- update all non-major dependencies (fff88f5)
- overlapping stuff (3131cd9)

### Other changes

- keep github.com/pion/rtp on v1 (7bfe0ac)
- go mod tidy (f7ff337)
- migrate config renovate.json (b03ab45)
- ci only on main branch (8eb586a)
- update renovate config (9b38714)
- update runner (3bd1c4b)
- ci jobs only need to run if actual code is changed (45c0ec9)
- updated readme (ba5d916)

### Uncategorized

- gofumpt and staticcheck fixes (2137f60)
- Add renovate.json (8af5625)
- improved readme (df68fe9)

## v0.1.0 (2026-11-17)

### Features

- HTTPS is opt-in (-tls) (5056217)
- -monitors N: a monitor of its own for each device, on demand (d85a7d3)
- -codec h265|av1 for lower bandwidth (e98e07a)
- GNOME (Mutter) backend (0dcf524)
- -scale for high-DPI tablets and -portrait (9d662e0)
- pen tablet and keyboard input from the viewer (dce9b00)
- stream stats overlay in the viewer (5d2ffa8)
- installable viewer (manifest, service worker, icons) and backoff reconnect (403a05f)
- persistent token, HTTPS with a local CA, QR code for the viewer URL (eedfe72)
- kde and sway backed [WIP] (81be4ff)
- improved docs (fa42c9f)
- latest improvements (efb90a0)
- fixes on hyprland (1684c6d)
- added deps list (eb4b137)
- added deps (5ae3ed3)
- porting to hyprland (d3f0c7a)
- some new features (420177c)

### Fixes

- ci (d50d02b)
- keep the access token in a cookie; explain a missing token (02b18c1)
- show connection errors plainly; log why a viewer didn't connect (7bb6a4d)
- one monitor created at a time; GNOME setup once the monitor appears (3853de8)

### Other changes

- added actions (60750e0)
- x265 restarts the sequence on a bitrate change, like VA-API (c2fd8cd)
- HTTPS and app install, QR code, pen and keyboard, scale and portrait, several monitors, codecs, GNOME (6b5b46f)
- refactor (d3888b6)

### Uncategorized

- first push (806565f)

