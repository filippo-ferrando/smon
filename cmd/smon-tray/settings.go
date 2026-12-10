package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// settings are the choices in the tray's Settings menu. Zero values mean
// "let smon pick", so a fresh tray runs smon with its automatic settings.
type settings struct {
	Mode     string  `json:"mode,omitempty"`     // "" (extend) or mirror
	Monitors int     `json:"monitors,omitempty"` // web: one per device, up to this many
	Size     string  `json:"size,omitempty"`     // WxH; "" auto
	FPS      int     `json:"fps,omitempty"`      // 0 auto
	Codec    string  `json:"codec,omitempty"`    // "" (h264), h265 or av1: web and usb only
	Pos      string  `json:"pos,omitempty"`      // "" auto, or right|left|above|below
	Scale    float64 `json:"scale,omitempty"`    // 0 auto
	Input    bool    `json:"input,omitempty"`
	Keyboard bool    `json:"keyboard,omitempty"`
	NoAudio  bool    `json:"no_audio,omitempty"`
	TLS      bool    `json:"tls,omitempty"`
	AOSP     bool    `json:"aosp,omitempty"`
}

// args is the smon command line for cmd (web, usb or cast) with these
// settings; target is the cast target. Settings that don't apply to cmd
// are left out, so smon never refuses the line.
func (s settings) args(cmd, target string) []string {
	a := []string{cmd, "-qr=false"}
	web := cmd == "web" || cmd == "usb"
	miracast := cmd == "cast" && strings.HasPrefix(target, "miracast:")
	extend := s.Mode != "mirror"
	if !extend {
		a = append(a, "-mode", "mirror")
	}
	if cmd == "web" && extend && s.Monitors > 1 {
		a = append(a, "-monitors", strconv.Itoa(s.Monitors))
	}
	if w, h, ok := strings.Cut(s.Size, "x"); ok {
		a = append(a, "-w", w, "-h", h)
	}
	if s.FPS > 0 {
		a = append(a, "-fps", strconv.Itoa(s.FPS))
	}
	if web && s.Codec != "" && s.Codec != "h264" {
		a = append(a, "-codec", s.Codec)
	}
	if extend && s.Pos != "" {
		a = append(a, "-pos", s.Pos)
	}
	if extend && s.Scale > 0 {
		a = append(a, "-scale", strconv.FormatFloat(s.Scale, 'f', -1, 64))
	}
	if s.Input && (web || miracast) {
		a = append(a, "-input")
	}
	if s.Keyboard && (web || miracast) {
		a = append(a, "-keyboard")
	}
	if s.NoAudio {
		a = append(a, "-audio=false")
	}
	if s.TLS && cmd == "web" {
		a = append(a, "-tls")
	}
	if s.AOSP && miracast {
		a = append(a, "-aosp")
	}
	if cmd == "cast" {
		a = append(a, target)
	}
	return a
}

// settingsPath is the tray's settings file, beside smon's own state.
func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "smon", "tray.json")
}

func loadSettings() settings {
	var s settings
	if b, err := os.ReadFile(settingsPath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func (s settings) save() error {
	p := settingsPath()
	if p == "" {
		return fmt.Errorf("no config directory")
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}
