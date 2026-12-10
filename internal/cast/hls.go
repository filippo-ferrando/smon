package cast

// HLS for receivers that only play a media URL (Google Cast's Default Media
// Receiver, Roku): 1-second segments, so a few seconds of latency.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"smon/internal/audio"
	"smon/internal/display"
	"smon/internal/gst"
	"smon/internal/logx"
)

// hlsStream is a running HLS encode and the server for it.
type hlsStream struct {
	URL string // the playlist, as the receiver sees it
	g   *gst.Pipeline
	dir string
	srv *http.Server
}

// startHLS encodes the display into HLS and serves it on addr for the
// receiver at peer. It returns once the playlist has segments: receivers
// fail a LOAD that 404s.
func startHLS(d *display.Display, kbps int, addr, peer string, snd *audio.Audio) (*hlsStream, error) {
	local, err := localIP(peer)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "smon-hls-")
	if err != nil {
		return nil, err
	}
	s := &hlsStream{dir: dir}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		s.Close()
		return nil, err
	}
	// The path is the secret: anyone on the LAN could otherwise watch.
	key := make([]byte, 12)
	_, _ = rand.Read(key)
	prefix := "/" + hex.EncodeToString(key) + "/"
	mux := http.NewServeMux()
	mux.Handle(prefix, http.StripPrefix(prefix, hlsHeaders(http.FileServer(http.Dir(dir)))))
	s.srv = &http.Server{Handler: mux}
	go func() { _ = s.srv.Serve(ln) }()
	s.URL = fmt.Sprintf("http://%s:%d%slive.m3u8", local, ln.Addr().(*net.TCPAddr).Port, prefix)

	tail := fmt.Sprintf("hlssink2 name=mux location=%s playlist-location=%s target-duration=1 max-files=6 playlist-length=3",
		filepath.Join(dir, "seg%05d.ts"), filepath.Join(dir, "live.m3u8"))
	if snd != nil {
		if src, err := snd.Source(); err != nil {
			logx.Warnf("audio", "audio off: %v", err)
		} else {
			tail += " pulsesrc device=" + src + " ! audioconvert ! audioresample ! audio/x-raw,rate=48000,channels=2 ! avenc_aac ! aacparse ! queue ! mux.audio"
		}
	}
	if s.g, err = d.Pipeline(kbps, d.W, d.H, d.FPS, d.FPS, tail); err != nil { // 1 s GOP: one keyframe per segment
		s.Close()
		return nil, err
	}
	for range 100 {
		if b, _ := os.ReadFile(filepath.Join(dir, "live.m3u8")); strings.Count(string(b), "#EXTINF") >= 2 {
			return s, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.Close()
	return nil, fmt.Errorf("hls: no segments after 10 s")
}

// hlsHeaders sets the types (mime.types may call .ts Qt translations), no
// caching for the live playlist, and CORS, which Cast receivers require.
func hlsHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		switch filepath.Ext(r.URL.Path) {
		case ".m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			w.Header().Set("Cache-Control", "no-cache")
		case ".ts":
			w.Header().Set("Content-Type", "video/mp2t")
		}
		h.ServeHTTP(w, r)
	})
}

// Wait blocks until the encode stops.
func (s *hlsStream) Wait() error { return s.g.Wait() }

// Close stops the encode and the server and removes the segments.
func (s *hlsStream) Close() {
	if s.g != nil {
		s.g.Stop()
	}
	if s.srv != nil {
		_ = s.srv.Shutdown(context.Background())
	}
	_ = os.RemoveAll(s.dir)
}
