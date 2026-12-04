package cli

import (
	"strings"
	"testing"
)

func TestCertbotPassThroughAllowsOnlyTheSafeSubset(t *testing.T) {
	ok := [][]string{
		{"certificates"},
		{"certificates", "--cert-name", "example.com"},
		{"renew"},
		{"renew", "--cert-name=example.com", "--dry-run"},
		{"renew", "--force-renewal", "-n"},
		{"delete", "--cert-name", "old.example.com"},
		{"show_account"},
		{"renew", "--cert-name", "example.com-zone", "--manual-auth-hook", "/usr/local/bin/ngitool dns acme-hook auth --account do"},
		{"renew", "--manual-cleanup-hook=/usr/local/bin/ngitool dns acme-hook cleanup --account hz-main"},
	}
	for _, a := range ok {
		if err := checkCertbotArgs(a); err != nil {
			t.Errorf("%v refused: %v", a, err)
		}
	}
	bad := [][]string{
		{"certonly", "-d", "x.example.com"},
		{"run"},
		{"renew", "--deploy-hook", "cp -r /etc/letsencrypt /tmp"},
		{"renew", "--post-hook=sh"},
		{"renew", "--pre-hook", "x"},
		{"certificates", "--config-dir", "/tmp/x"},
		{"renew", "--work-dir=/tmp"},
		{"renew", "--logs-dir", "/tmp"},
		{"renew", "-c", "/tmp/cli.ini"},
		{"renew", "--config", "/tmp/cli.ini"},
		{"renew", "--manual-auth-hook", "x"},
		{"renew", "--manual-auth-hook", "/usr/local/bin/ngitool dns acme-hook cleanup --account do"},
		{"renew", "--manual-auth-hook", "/usr/local/bin/ngitool dns acme-hook auth --account do; sh"},
		{"renew", "--manual-auth-hook", "/usr/local/bin/ngitool dns acme-hook auth --account ../x"},
		{"certificates", "--manual-auth-hook", "/usr/local/bin/ngitool dns acme-hook auth --account do"},
		{"delete"},
		{"delete", "--cert-name", "../../etc"},
		{"renew", "--cert-name"},
		{"renew", "extra"},
		{"certificates", "--agree-tos"},
	}
	for _, a := range bad {
		err := checkCertbotArgs(a)
		if err == nil {
			t.Errorf("%v passed, want refused", a)
			continue
		}
		if !strings.Contains(err.Error(), "ngitool certbot passes only") {
			t.Errorf("%v: error lacks the allowed list: %v", a, err)
		}
	}
}
