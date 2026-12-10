package cast

import "testing"

func TestSrtURL(t *testing.T) {
	for in, want := range map[string]string{
		"srt://:9000":                 "srt://:9000?mode=listener",
		"srt://10.0.0.2:9000":         "srt://10.0.0.2:9000",
		"srt://:9000?mode=rendezvous": "srt://:9000?mode=rendezvous",
	} {
		if got := srtURL(in); got != want {
			t.Errorf("srtURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckCodecs(t *testing.T) {
	for _, c := range []struct {
		target, codec string
		ok            bool
	}{
		{"rtmp://x/live", "h265", false},
		{"srt://:9000", "av1", false},
		{"miracast:tv", "h265", false},
		{"ftp://x", "h264", false},
		{"webos:1.2.3.4", "av1", true},
	} {
		if err := Check(c.target, c.codec); (err == nil) != c.ok {
			t.Errorf("Check(%q, %q) = %v", c.target, c.codec, err)
		}
	}
	if !AAC("srt://:9000") || !AAC("miracast:tv") || AAC("webos:1.2.3.4") || AAC("") {
		t.Error("AAC: wrong target classification")
	}
}
