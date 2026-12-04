package apply

import "testing"

func TestEmergLinesIgnoreAccessLogNoise(t *testing.T) {
	log := `172.30.0.1 - - [08/Nov/2026:10:00:00 +0000] "GET /[alert]x HTTP/1.1" 404 153 "-" "curl"
172.30.0.1 - - [08/Nov/2026:10:00:01 +0000] "GET /?q=[emerg] HTTP/1.1" 200 12 "-" "curl"
2026/11/08 10:00:02 [notice] 1#1: signal 1 (SIGHUP) received from 40, reconfiguring
2026/11/08 10:00:02 [notice] 1#1: reconfiguring`
	if got := emergLines(log); got != "" {
		t.Errorf("access-log lines and notices are not failures: %q", got)
	}
	bind := "2026/11/08 10:00:02 [emerg] 1#1: bind() to 0.0.0.0:8443 failed (98: Address in use)"
	if got := emergLines(log + "\n" + bind); got != bind {
		t.Errorf("error-log emerg line: %q", got)
	}
	if got := emergLines(`nginx: [alert] could not open error log file`); got == "" {
		t.Error("nginx: [alert] on stderr is a failure")
	}
}
