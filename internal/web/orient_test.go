package web

import "testing"

func TestParseOrient(t *testing.T) {
	for _, c := range []struct {
		msg          string
		portrait, ok bool
	}{
		{`{"t":"orient","portrait":true}`, true, true},
		{`{"t":"orient","portrait":false}`, false, true},
		{`{"t":"orient"}`, false, true},
		{`{"t":"key"}`, false, false},
		{`{"t":"d","id":1,"x":0.5,"y":0.5}`, false, false},
		{`{"t":"s","s":"\"orient\""}`, false, false}, // typed text that says orient
		{`not json "orient"`, false, false},
	} {
		o, ok := parseOrient([]byte(c.msg))
		if p := o.Portrait; p != c.portrait || ok != c.ok {
			t.Errorf("%s: %v %v, want %v %v", c.msg, p, ok, c.portrait, c.ok)
		}
	}
}

func TestFitViewer(t *testing.T) {
	for _, c := range []struct {
		long, short int
		dpr         float64
		auto        bool
		want        *fitSize
	}{
		{2560, 1600, 2, true, &fitSize{2560, 1600, 2}},    // tablet: 1280x800 logical
		{2732, 2048, 2, true, &fitSize{2560, 1912, 2}},    // capped at fitMaxLong
		{1920, 1080, 1, true, &fitSize{1920, 1080, 1}},    // laptop
		{2556, 1179, 3, true, &fitSize{2552, 1176, 1.75}}, // phone: stays >= 1280 logical wide
		{2560, 1600, 2, false, &fitSize{2560, 1600, 0}},   // -scale given: keep it
		{0, 0, 0, true, nil},                              // an older page: no size
	} {
		got := fitViewer(c.long, c.short, c.dpr, c.auto)
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("fitViewer(%d, %d, %g) = %+v, want %+v", c.long, c.short, c.dpr, got, c.want)
		}
	}
	if o, ok := parseOrient([]byte(`{"t":"orient","portrait":true,"long":2560,"short":1600,"dpr":2}`)); !ok || o.Long != 2560 || o.Short != 1600 || o.DPR != 2 {
		t.Errorf("parseOrient with size: %+v", o)
	}
}
