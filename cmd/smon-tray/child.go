package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"
)

// event is one line smon writes with SMON_EVENTS=1 (see logx.Event).
type event struct {
	Event   string `json:"event"` // ready, viewer, cast or error
	URL     string `json:"url"`
	ID      string `json:"id"`
	State   string `json:"state"`
	Monitor int    `json:"monitor"`
	Device  string `json:"device"`
	Target  string `json:"target"`
	Size    string `json:"size"`
	Msg     string `json:"msg"`
}

// child is one running smon.
type child struct {
	cmd     *exec.Cmd
	events  chan event    // closed once smon's event pipe ends
	exited  chan struct{} // closed once smon exited; err is set then
	err     error
	stopped atomic.Bool // the tray stopped it: its exit is no failure
}

// smonPath is the smon next to this program, else the one on PATH.
func smonPath() string {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "smon")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "smon"
}

// runtimeFile is a file of the tray's in $XDG_RUNTIME_DIR (or the temp dir).
func runtimeFile(name string) string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, name)
}

// startSmon runs smon with args, its output in the log file and its events
// on a pipe at fd 3.
func startSmon(args []string) (*child, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	logf, err := os.Create(runtimeFile("smon.log"))
	if err != nil {
		r.Close()
		w.Close()
		return nil, err
	}
	cmd := exec.Command(smonPath(), args...)
	cmd.Env = append(os.Environ(), "SMON_EVENTS=1", "NO_COLOR=1")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.ExtraFiles = []*os.File{w} // fd 3
	err = cmd.Start()
	w.Close()
	logf.Close() // smon has its own copies
	if err != nil {
		r.Close()
		return nil, err
	}
	c := &child{cmd: cmd, events: make(chan event, 16), exited: make(chan struct{})}
	go func() {
		c.err = cmd.Wait()
		close(c.exited)
	}()
	go func() {
		defer close(c.events)
		defer r.Close()
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			var e event
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				c.events <- e
			}
		}
	}()
	return c, nil
}

// stop asks smon to exit (SIGTERM: it removes its monitors and sound output
// first) and waits for it; after 8 s it kills it.
func (c *child) stop() {
	c.stopped.Store(true)
	_ = c.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-c.exited:
	case <-time.After(8 * time.Second):
		_ = c.cmd.Process.Kill()
		<-c.exited
	}
}
