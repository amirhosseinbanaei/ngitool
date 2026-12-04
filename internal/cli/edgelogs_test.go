package cli

import "testing"

func TestEdgeLogsKeepErrorLinesOfTheHost(t *testing.T) {
	h := "asansabt.example.com"
	for _, l := range []string{
		`1.2.3.4 - - [08/Nov/2026:04:00:00 +0000] asansabt.example.com "GET / HTTP/1.1" 502 157`,
		`2026/11/08 04:00:00 [error] 30#30: *1 connect() failed (111: Connection refused) while connecting to upstream, client: 1.2.3.4, server: asansabt.example.com, request: "GET / HTTP/1.1", upstream: "http://172.30.0.10:3005/", host: "asansabt.example.com"`,
		`2026/11/08 04:00:00 [error] 30#30: *2 upstream timed out, client: 1.2.3.4, server: _, request: "GET / HTTP/1.1", host: "asansabt.example.com:443"`,
	} {
		if !logLineFor(l, h) {
			t.Errorf("dropped: %s", l)
		}
	}
	if logLineFor(`2026/11/08 [error] server: other.example.com, host: "other.example.com"`, h) {
		t.Error("kept another host's line")
	}
}
