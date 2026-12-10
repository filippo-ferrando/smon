package cast

import "testing"

func TestSamsungEvent(t *testing.T) {
	for _, c := range []struct {
		msg       string
		token     string
		connected bool
		err       bool
	}{
		{`{"event":"ms.channel.connect","data":{"clients":[],"id":"x","token":"12345678"}}`, "12345678", true, false},
		{`{"event":"ms.channel.connect","data":{"clients":[]}}`, "", true, false},
		{`{"event":"ms.channel.unauthorized"}`, "", false, true},
		{`{"event":"ms.channel.clientConnect","data":{}}`, "", false, false},
		{`not json`, "", false, false},
	} {
		tok, ok, err := samsungEvent([]byte(c.msg))
		if tok != c.token || ok != c.connected || (err != nil) != c.err {
			t.Errorf("samsungEvent(%s) = %q, %v, %v", c.msg, tok, ok, err)
		}
	}
}
