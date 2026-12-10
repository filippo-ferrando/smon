package main

import (
	"sync"

	"github.com/godbus/dbus/v5"
)

const (
	notifyDest  = "org.freedesktop.Notifications"
	notifyPath  = "/org/freedesktop/Notifications"
	notifyIface = "org.freedesktop.Notifications"
)

// action is a button on a notification.
type action struct {
	key, label string
	do         func()
}

// notifier shows desktop notifications, one at a time: each replaces the
// last, so the tray never stacks a pile of them.
type notifier struct {
	bus     *dbus.Conn
	mu      sync.Mutex
	last    uint32
	actions map[string]func() // of the last notification
}

func newNotifier(bus *dbus.Conn) *notifier {
	n := &notifier{bus: bus, actions: map[string]func(){}}
	_ = bus.AddMatchSignal(dbus.WithMatchInterface(notifyIface), dbus.WithMatchMember("ActionInvoked"))
	sigs := make(chan *dbus.Signal, 8)
	bus.Signal(sigs)
	go func() {
		for s := range sigs {
			if s.Name != notifyIface+".ActionInvoked" || len(s.Body) < 2 {
				continue
			}
			id, _ := s.Body[0].(uint32)
			key, _ := s.Body[1].(string)
			n.mu.Lock()
			do := n.actions[key]
			if id != n.last {
				do = nil
			}
			n.mu.Unlock()
			if do != nil {
				go do()
			}
		}
	}()
	return n
}

// send shows summary and body, with the picture at image (a file; "" for
// none) and buttons for acts.
func (n *notifier) send(summary, body, image string, acts ...action) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var keys []string
	n.actions = map[string]func(){}
	for _, a := range acts {
		keys = append(keys, a.key, a.label)
		n.actions[a.key] = a.do
	}
	hints := map[string]dbus.Variant{}
	if image != "" {
		hints["image-path"] = dbus.MakeVariant("file://" + image)
	}
	var id uint32
	if n.bus.Object(notifyDest, notifyPath).Call(notifyIface+".Notify", 0,
		"smon", n.last, "video-display", summary, body, keys, hints, int32(-1)).Store(&id) == nil {
		n.last = id
	}
}
