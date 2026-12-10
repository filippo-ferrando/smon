# Compositors

smon needs two things from a compositor: a way to create a virtual output, and an
xdg-desktop-portal ScreenCast implementation to capture it. The portal part is the same
everywhere. The output, placement, scale and input mapping are what each backend implements.

| | umbriel | Hyprland | Sway | labwc | KDE Plasma | GNOME |
| --- | --- | --- | --- | --- | --- | --- |
| Detected by | `umbriel` on `PATH` | `$HYPRLAND_INSTANCE_SIGNATURE` set | `$SWAYSOCK` set | `$LABWC_PID` set | `$KDE_FULL_SESSION=true` or `KDE` in `$XDG_CURRENT_DESKTOP` | `GNOME` in `$XDG_CURRENT_DESKTOP` |
| Virtual output | `umbriel output-create` | `hyprctl output create headless` | `swaymsg create_output` | Its `VirtualOutputAdd` keybind, pressed by smon | The portal (ScreenCast `VIRTUAL` source) | The portal (ScreenCast `VIRTUAL` source) |
| Output name | `SMON-<n>` | `SMON-<n>` | `HEADLESS-<n>` | `SMON-<n>` | `Virtual-…` | `Meta-<n>` |
| Size | `-w`/`-h`/`-fps` | `-w`/`-h`/`-fps` | `-w`/`-h`/`-fps` | `-w`/`-h`/`-fps` | Chosen in the portal dialog (6.8+), else 1920x1080 at 60 Hz | `-w`/`-h` |
| `-scale` | `output.<name>.scale` | Monitor rule | `output … scale` | `wlr-randr --scale` | `kscreen-doctor` | Mutter DisplayConfig (nearest supported scale) |
| Default placement | Saved display layout | `auto-right` | Sway's default | labwc's default | KWin's default | Mutter's default |
| Share picker | umbriel share picker | hyprland-share-picker | xdg-desktop-portal-wlr chooser | xdg-desktop-portal-wlr chooser | Plasma's share dialog | GNOME's share dialog |
| Touch and pen mapping | All touchscreens / tablets | Only smon's devices (with a fallback) | Only smon's devices | `rc.xml` rules you add: smon's touchscreen, every tablet | Only smon's devices | Only smon's devices |

Every feature works on all six, with the differences listed here. X11 is supported too, with
its own [section](#x11). labwc needs a
[one-time setup](#setup-on-labwc) in `rc.xml`.

> **Note:** the Sway, labwc, KDE Plasma and GNOME backends were written from the compositors' sources
> and are covered by unit tests, but have not been run on real sessions yet. Reports are welcome.

## umbriel

Requires umbriel and `xdg-desktop-portal-umbriel`.

### Virtual output on umbriel

In extend mode smon creates SMON-1 with `umbriel output-create` at `-w`x`-h`@`-fps`, after
removing any stale SMON-1 left behind by a crash. It destroys the output on exit.

### Placement on umbriel

SMON-1 follows your saved display layout (`~/.config/umbriel/outputs.toml`, written by the
displays plugin), so move it with the displays plugin like any other monitor.

`-pos right|left|above|below` sets only an initial position, as a runtime override. As soon
as you rearrange displays in the plugin, smon drops its override so the plugin's layout
applies. On exit, smon removes any override it set.

### Share picker on umbriel

The first run of each mode opens the umbriel share picker. In extend mode pick **SMON-1**; in
mirror mode pick the screen to duplicate. See [The share picker](usage.md#the-share-picker).

### Scale on umbriel

`-scale` sets the runtime override `output.SMON-<n>.scale`, removed on exit.

### Touch input on umbriel

smon maps its touchscreen with the runtime setting `input.touch.map_to_output`, and its pen with
`input.tablet.map_to_output`, both removed on exit. Those umbriel settings cover **every**
touchscreen and tablet, so a built-in touch panel also maps to the shared screen while smon
runs. For the same reason, with [several monitors](usage.md#several-monitors) touch and pen work
on SMON-1 only.

## Hyprland

Requires Hyprland **0.42 or newer** and `xdg-desktop-portal-hyprland`.

smon drives Hyprland with `hyprctl`. Runtime rules go through `hyprctl eval` (Lua) when the
session uses a Lua config, which Hyprland 0.57+ always does, and through `hyprctl keyword` with
a hyprlang config. Nothing is written to your config files, and these rules last only for the
session.

### Virtual output on Hyprland

`hyprctl output create headless SMON-1`. smon sets a runtime monitor rule for its size and
refresh rate, and removes the output on exit.

### Placement on Hyprland

With no `-pos`, SMON-1 goes `auto-right`. `-pos right|left|above|below` places it next to your
other monitors.

To keep it somewhere specific, add a monitor rule to your config, for example:

```ini
monitor = SMON-1, 1920x1080@30, -1920x0, 1
```

The `-w`, `-h` and `-fps` flags still apply when the output is created.

### Share picker on Hyprland

xdg-desktop-portal-hyprland shows hyprland-share-picker. Pick SMON-1 (extend) or the screen to
duplicate (mirror), and tick **Allow a restore token** so later runs skip the picker.

### Touch input on Hyprland

`-input` maps only smon's own touchscreen (`device[smon-touchscreen]:output`), so a built-in
touch panel keeps working on its own screen. If a hyprlang config rejects per-device rules,
smon falls back to `input:touchdevice:output` (every touchscreen) and restores the previous
value on exit.

## Sway

Requires Sway **1.8 or newer** (for `create_output` and `output … unplug`) and
`xdg-desktop-portal-wlr`, ideally **0.9 or newer**.

smon drives Sway with `swaymsg`. All changes are runtime commands. Nothing is written to your
config files.

### Virtual output on Sway

`swaymsg create_output` adds a headless output. Sway names it itself (`HEADLESS-<n>`, a new
number every time), so smon finds it by comparing the outputs before and after. smon then sets
its mode to `-w`x`-h`@`-fps` and removes it on exit (`output … unplug`). The name is kept in
`~/.config/smon/sway-output`, so a run after a crash removes the leftover output.

### Placement on Sway

With no `-pos`, Sway places the output itself (to the right of the others). `-pos
right|left|above|below` places it next to your other monitors. Move it later with
`swaymsg output HEADLESS-<n> pos X Y` or a tool such as wdisplays.

### Share picker on Sway

xdg-desktop-portal-wlr picks the output with the chooser set in its config (`chooser_type`,
by default slurp, wmenu, wofi, rofi and others, whichever is installed). Pick the new
`HEADLESS-<n>` output in extend mode.

- The portal returns the output's name (`mapping_id`) from version 0.9. With older versions,
  smon finds the output by its position.
- The portal hands out restore tokens only when it runs with `XDPW_PERSIST_MODE=transient` or
  `permanent` in its environment. Even then extend mode asks every time, because the token
  names the output and Sway names it differently on each run.

### Touch input on Sway

`-input` maps only smon's touchscreen (`input 4617:21312:smon_touchscreen map_to_output …`),
so a built-in touch panel keeps working on its own screen. On exit smon resets the rule to
`map_to_output *`.

## labwc

Requires labwc **0.7.1 or newer** (for the `VirtualOutputAdd` and `VirtualOutputRemove`
actions and per-device touch rules), `xdg-desktop-portal-wlr`, `wlr-randr`, and write access to `/dev/uinput` (see
[Touch input permissions](installation.md#touch-input-permissions)), even without `-input`.

labwc has no IPC: its actions run only from keybinds, menus and mouse bindings, and touch and
pen mapping live only in `rc.xml`. smon never edits your config, so labwc needs a **one-time
setup** in `~/.config/labwc/rc.xml`. smon then presses those keybinds itself and handles
everything else at runtime.

### Setup on labwc

Add a pair of keybinds for each monitor inside `<keyboard>`: SMON-1 for one monitor, up to
SMON-8 with `-monitors`. Monitor n is added with **Super+Ctrl+F\<n\>** and removed with
**Super+Alt+F\<n\>**. smon presses exactly these keys, so they can't be changed.

```xml
<keyboard>
  <keybind key="W-C-F1"><action name="VirtualOutputAdd" output_name="SMON-1" /></keybind>
  <keybind key="W-A-F1"><action name="VirtualOutputRemove" output_name="SMON-1" /></keybind>
  <!-- with -monitors 2 and up -->
  <keybind key="W-C-F2"><action name="VirtualOutputAdd" output_name="SMON-2" /></keybind>
  <keybind key="W-A-F2"><action name="VirtualOutputRemove" output_name="SMON-2" /></keybind>
</keyboard>
```

For `-input`, also map smon's touchscreen and pen (at the top level of `<labwc_config>`):

```xml
<touch deviceName="smon touchscreen" mapToOutput="SMON-1" />
<touch deviceName="smon touchscreen 2" mapToOutput="SMON-2" />
<tablet mapToOutput="SMON-1" />
```

Then run `labwc --reconfigure`. If a keybind is missing, smon stops with an error that prints
the lines to add; if a touch or tablet rule is missing, it warns and prints the rule.

### Virtual output on labwc

smon presses Super+Ctrl+F\<n\> on its own uinput keyboard (`smon shortcuts`), waits for
**SMON-n** to appear, then sets its mode to `-w`x`-h`@`-fps` with `wlr-randr`. On exit it
presses Super+Alt+F\<n\>. A SMON-n left by a crash is removed the same way before the new one
is made. The keybinds work wherever the keyboard focus is, but not while the screen is locked.

### Placement on labwc

With no `-pos`, labwc places the output to the right of the others. `-pos
right|left|above|below` places it next to your other monitors with `wlr-randr`. Move it later
with `wlr-randr --output SMON-1 --pos X,Y` or a tool such as wdisplays.

### Scale on labwc

`-scale` sets the output's scale with `wlr-randr --scale`.

### Share picker on labwc

xdg-desktop-portal-wlr picks the output with its chooser (see [Sway](#share-picker-on-sway)).
Pick **SMON-1** in extend mode. The portal hands out restore tokens only with
`XDPW_PERSIST_MODE=transient` or `permanent` set. Unlike on Sway, the output keeps its name
between runs, so extend mode can skip the picker too.

### Touch input on labwc

labwc maps input only from `rc.xml`, so the rules in [Setup on labwc](#setup-on-labwc) do the
mapping and smon only checks that they are there. Touch rules name smon's own touchscreen, so a
built-in touch panel keeps working. labwc has a single `<tablet>` rule for **every** pen
tablet: with it, a drawing tablet you own also maps to SMON-1, and with
[several monitors](usage.md#several-monitors) the pen works on one monitor only.

## KDE Plasma

Requires Plasma **6** with `xdg-desktop-portal-kde`, `kscreen-doctor` (for `-pos`) and
`kwriteconfig6` (to clean up the touch mapping). Plasma installs all three.

### Virtual output on KDE Plasma

Plasma has no command to create an output. In extend mode smon asks the ScreenCast portal for a
**virtual** source instead, and the portal creates the output (`Virtual-…`). KWin removes it
when smon closes the portal session.

- The portal decides the size. Plasma **6.8+** lets you choose a resolution in the share
  dialog; earlier versions always use 1920x1080. `-w`/`-h` don't apply, and smon warns when
  the size differs from them. The refresh rate is 60 Hz; smon still streams at `-fps`.
- The portal names the output (`mapping_id`) from 6.8. On earlier versions smon finds it as the
  output that appeared after the request.

### Placement on KDE Plasma

With no `-pos`, KWin places the output. `-pos right|left|above|below` moves it next to your
other monitors with `kscreen-doctor` once it exists. You can also drag it in *System Settings →
Display & Monitor*.

### Share picker on KDE Plasma

The first run of extend mode shows a dialog to create a virtual display for smon. Accept it,
and keep **Allow the application to do this without asking next time** ticked: from Plasma 6.3
later runs then skip the dialog and recreate the display at the same size. In mirror mode pick
the screen to duplicate.

### Touch input on KDE Plasma

`-input` maps only smon's touchscreen, through KWin's input-device D-Bus interface
(`outputName`). KWin saves that mapping in `~/.config/kcminputrc`. smon removes its entry on exit.

## GNOME

Requires GNOME Shell (Mutter) with `xdg-desktop-portal-gnome`, and `gsettings` (glib2) for
touch and pen mapping. smon talks to Mutter's `org.gnome.Mutter.DisplayConfig` D-Bus interface.

### Virtual output on GNOME

As on KDE Plasma, smon asks the ScreenCast portal for a **virtual** source and the portal makes
the monitor (`Meta-<n>`); it goes away when smon closes the portal session. Mutter sizes a
virtual monitor from the video format the reader asks for, so smon requests `-w`x`-h` in the
capture and the monitor takes that size. Because the monitor may only appear once the stream
runs, smon names, places, scales and maps input to it then, waiting up to 10 seconds for it to
show up in the display layout.

### Placement and scale on GNOME

With `-pos` or `-scale`, smon applies a **temporary** monitor configuration through
DisplayConfig: the current layout, with the new monitor moved and scaled. Temporary means
Mutter never saves it to `monitors.xml`. Mutter accepts only the scales a mode supports, so
smon picks the nearest one. You can also arrange the monitor in *Settings → Displays*.

### Share picker on GNOME

The first run of extend mode shows GNOME's share dialog: choose the virtual monitor. Allow it
to remember the choice so later runs skip the dialog.

### Touch input on GNOME

`-input` sets the `output` key of the `org.gnome.desktop.peripherals.touchscreen` (and, for
the pen, `org.gnome.desktop.peripherals.tablet`) settings at the path of smon's own device ids
(`1209:5340`, `1209:5341`; later monitors have their own), naming the virtual monitor. The
settings apply only to smon's devices, and smon resets them on exit.

## X11

Any X11 session (`$XDG_SESSION_TYPE=x11`, or `$DISPLAY` without `$WAYLAND_DISPLAY`), or
`-compositor x11`. Needs `xrandr`, `xinput` for `-input`, and GStreamer's `ximagesrc`
(gst-plugins-good). X has no ScreenCast portal for a monitor smon makes, so smon captures the
screen itself with `ximagesrc`; there is no share picker.

### Mirror on X11

`-mode mirror` duplicates the primary screen. It works with any X server and window manager.

### Virtual output on X11 (experimental)

`-mode extend` takes one of two routes:

- **A VIRTUAL head**, when `xrandr` lists a disconnected `VIRTUAL1` (the intel driver, or
  modesetting with `Option "VirtualHeads" "1"` in the `Device` section of `xorg.conf`): smon
  gives it a mode with `xrandr --newmode`/`--addmode` and turns it on beside the primary screen.
  It behaves like a plugged-in monitor. This is the better route.
- **Otherwise, a RandR monitor** on new screen area: smon grows the screen with `xrandr --fb` and
  declares `SMON-<n>` there with `xrandr --setmonitor`. Window managers that follow RandR
  monitors (most current ones) treat it as a screen. Only `-pos right` and `below` work,
  because X coordinates start at 0.

On exit smon turns the head off and removes its mode, or deletes the monitor and shrinks the
screen back. A crashed run's leftovers are removed on the next start.

### Scale and placement on X11

X11 has no per-monitor scale: `-scale` is ignored (set the desktop's DPI instead), and the web
viewer's automatic scale does not apply. `-pos` places the output relative to the primary screen.

### Touch input on X11

`-input` sets the `Coordinate Transformation Matrix` of smon's touchscreen and pen with
`xinput`, which confines them to the monitor (this works for RandR monitors too, unlike
`xinput map-to-output`).

## Other compositors

Support for more Wayland compositors is planned. If you want to add one, see
[Adding a compositor](architecture.md#adding-a-compositor).
