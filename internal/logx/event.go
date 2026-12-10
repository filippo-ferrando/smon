package logx

import (
	"encoding/json"
	"os"
	"sync"
	"syscall"
)

// events is where Event writes: fd 3, when a program that runs smon (smon-tray)
// asks with SMON_EVENTS=1 and passes a pipe there. nil: nobody listens.
var events = func() *os.File {
	if os.Getenv("SMON_EVENTS") != "1" {
		return nil
	}
	syscall.CloseOnExec(3) // not for the helpers smon runs
	return os.NewFile(3, "smon-events")
}()

var eventMu sync.Mutex

// Event reports something a controlling program cares about, as one JSON
// line: {"event":kind, ...fields}. It does nothing unless SMON_EVENTS=1.
//
//	ready   {url}                          the viewer URL is up (web, usb)
//	viewer  {id, state, monitor, device}   a viewer connected or disconnected
//	cast    {target, state[, size]}        starting, playing or stopped
//	error   {msg}                          smon is about to exit with it
func Event(kind string, fields map[string]any) {
	if events == nil {
		return
	}
	m := map[string]any{"event": kind}
	for k, v := range fields {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	eventMu.Lock()
	defer eventMu.Unlock()
	_, _ = events.Write(append(b, '\n'))
}
