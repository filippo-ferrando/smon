package cast

import (
	"strings"
	"testing"
)

func TestSSDPLocation(t *testing.T) {
	reply := "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nLOCATION: http://192.168.1.50:9197/dmr\r\nST: urn:schemas-upnp-org:service:AVTransport:1\r\n\r\n"
	if got := ssdpLocation([]byte(reply)); got != "http://192.168.1.50:9197/dmr" {
		t.Errorf("ssdpLocation = %q", got)
	}
	if got := ssdpLocation([]byte("garbage")); got != "" {
		t.Errorf("ssdpLocation(garbage) = %q", got)
	}
}

func TestParseRenderer(t *testing.T) {
	// AVTransport in an embedded device, relative control URL.
	desc := `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
 <device><friendlyName>Living Room TV</friendlyName>
  <serviceList><service><serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType><controlURL>/rc</controlURL></service></serviceList>
  <deviceList><device><friendlyName>inner</friendlyName>
   <serviceList><service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><controlURL>upnp/control/AVTransport1</controlURL></service></serviceList>
  </device></deviceList>
 </device>
</root>`
	r, err := parseRenderer("http://192.168.1.50:9197/dmr/desc.xml", []byte(desc))
	if err != nil {
		t.Fatal(err)
	}
	want := dlnaRenderer{Name: "Living Room TV", Host: "192.168.1.50", Service: "urn:schemas-upnp-org:service:AVTransport:1", Control: "http://192.168.1.50:9197/dmr/upnp/control/AVTransport1"}
	if r != want {
		t.Errorf("parseRenderer = %+v, want %+v", r, want)
	}
	if _, err := parseRenderer("http://x/", []byte(`<root><device><friendlyName>x</friendlyName></device></root>`)); err == nil {
		t.Error("no AVTransport: want an error")
	}
	if !strings.Contains(didl("http://a/b?c&d"), "http://a/b?c&amp;d</res>") {
		t.Error("didl: URL not escaped")
	}
}

func TestTSFeedTakeover(t *testing.T) {
	f := &tsFeed{}
	a := f.attach()
	f.send([]byte("1"))
	if got := string(<-a); got != "1" {
		t.Fatalf("first client got %q", got)
	}
	b := f.attach() // a second client takes over
	if _, ok := <-a; ok {
		t.Fatal("first client still fed after takeover")
	}
	f.detach(a) // the first handler's deferred detach must not touch b
	f.send([]byte("2"))
	if got := string(<-b); got != "2" {
		t.Fatalf("second client got %q", got)
	}
	f.detach(b)
	f.send([]byte("3")) // no client: dropped, no panic
}
