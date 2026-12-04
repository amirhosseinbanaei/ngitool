package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCF is Cloudflare for several tokens: each token sees its zones; DNS
// records; Origin CA signs the CSR with a throwaway CA.
type fakeCF struct {
	mu      sync.Mutex
	zones   map[string][]string // token → zone names
	records map[string][]map[string]any
	origin  [][]string // hostnames of every Origin CA request
	caKey   *ecdsa.PrivateKey
	caCert  *x509.Certificate
}

func newFakeCF(t *testing.T, zones map[string][]string) *fakeCF {
	t.Helper()
	f := &fakeCF{zones: zones, records: map[string][]map[string]any{}}
	f.caKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake origin CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &f.caKey.PublicKey, f.caKey)
	f.caCert, _ = x509.ParseCertificate(der)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("NGITOOL_DNS_CLOUDFLARE_URL", srv.URL)
	return f
}

func (f *fakeCF) originCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.origin)
}

func zoneID(name string) string { return "id-" + strings.ReplaceAll(name, ".", "-") }

func (f *fakeCF) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, result any, errs ...string) {
		w.WriteHeader(code)
		env := map[string]any{"success": len(errs) == 0, "result": result, "errors": []map[string]any{}}
		for _, e := range errs {
			env["errors"] = append(env["errors"].([]map[string]any), map[string]any{"code": 10000, "message": e})
		}
		_ = json.NewEncoder(w).Encode(env)
	}
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	zs, ok := f.zones[tok]
	if !ok {
		reply(401, nil, "Invalid API Token")
		return
	}
	switch {
	case r.URL.Path == "/user/tokens/verify":
		reply(200, map[string]string{"status": "active"})
	case r.URL.Path == "/zones":
		name := r.URL.Query().Get("name")
		out := []map[string]string{}
		for _, z := range zs {
			if name == "" || name == z {
				out = append(out, map[string]string{"id": zoneID(z), "name": z})
			}
		}
		reply(200, out)
	case strings.HasSuffix(r.URL.Path, "/dns_records") && r.Method == http.MethodGet:
		out := []map[string]any{}
		for _, rec := range f.records[tok] {
			if rec["name"] == r.URL.Query().Get("name") {
				out = append(out, rec)
			}
		}
		reply(200, out)
	case strings.HasSuffix(r.URL.Path, "/dns_records") && r.Method == http.MethodPost:
		rec := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&rec)
		rec["id"] = "r" + strconv.Itoa(len(f.records[tok])+1)
		f.records[tok] = append(f.records[tok], rec)
		reply(200, rec)
	case r.URL.Path == "/certificates" && r.Method == http.MethodGet:
		reply(200, []any{})
	case r.URL.Path == "/certificates" && r.Method == http.MethodPost:
		var body struct {
			Hostnames []string `json:"hostnames"`
			CSR       string   `json:"csr"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		blk, _ := pem.Decode([]byte(body.CSR))
		csr, err := x509.ParseCertificateRequest(blk.Bytes)
		if err != nil {
			reply(400, nil, "bad CSR")
			return
		}
		f.origin = append(f.origin, body.Hostnames)
		tpl := &x509.Certificate{SerialNumber: big.NewInt(int64(len(f.origin) + 1)), Subject: pkix.Name{CommonName: body.Hostnames[0]}, DNSNames: body.Hostnames,
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(15 * 365 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, tpl, f.caCert, csr.PublicKey, f.caKey)
		if err != nil {
			reply(500, nil, err.Error())
			return
		}
		reply(200, map[string]string{"certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))})
	default:
		reply(404, nil, "no route "+r.URL.Path)
	}
}

// fakeDOcli is DigitalOcean's domains API for one token.
type fakeDOcli struct {
	mu      sync.Mutex
	token   string
	domains []string
	records []map[string]any
	next    int
}

func newFakeDO(t *testing.T, token string, domains ...string) *fakeDOcli {
	f := &fakeDOcli{token: token, domains: domains, next: 10}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("NGITOOL_DNS_DIGITALOCEAN_URL", srv.URL)
	return f
}

func (f *fakeDOcli) txt() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.records {
		if r["type"] == "TXT" {
			out = append(out, r["name"].(string)+"="+r["data"].(string))
		}
	}
	return out
}

func (f *fakeDOcli) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, v any) {
		w.WriteHeader(code)
		if v != nil {
			_ = json.NewEncoder(w).Encode(v)
		}
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		reply(401, map[string]string{"id": "unauthorized", "message": "Unable to authenticate you"})
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	has := func(d string) bool {
		for _, x := range f.domains {
			if x == d {
				return true
			}
		}
		return false
	}
	switch {
	case r.URL.Path == "/account":
		reply(200, map[string]any{"account": map[string]string{"status": "active"}})
	case len(parts) == 1:
		var ds []map[string]string
		for _, d := range f.domains {
			ds = append(ds, map[string]string{"name": d})
		}
		reply(200, map[string]any{"domains": ds})
	case len(parts) == 2:
		if !has(parts[1]) {
			reply(404, map[string]string{"id": "not_found", "message": "not found"})
			return
		}
		reply(200, map[string]any{"domain": map[string]string{"name": parts[1]}})
	case len(parts) >= 3 && r.Method == http.MethodGet:
		zone := parts[1]
		name, typ := r.URL.Query().Get("name"), r.URL.Query().Get("type")
		out := []map[string]any{}
		for _, rec := range f.records {
			full := rec["name"].(string) + "." + zone
			if rec["name"] == "@" {
				full = zone
			}
			if full == name && (typ == "" || rec["type"] == typ) {
				out = append(out, rec)
			}
		}
		reply(200, map[string]any{"domain_records": out})
	case len(parts) == 3 && r.Method == http.MethodPost:
		rec := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&rec)
		f.next++
		rec["id"] = f.next
		f.records = append(f.records, rec)
		reply(201, map[string]any{"domain_record": rec})
	case len(parts) == 4 && r.Method == http.MethodDelete:
		id, _ := strconv.Atoi(parts[3])
		keep := f.records[:0]
		for _, rec := range f.records {
			if fmt.Sprint(rec["id"]) != strconv.Itoa(id) {
				keep = append(keep, rec)
			}
		}
		f.records = keep
		w.WriteHeader(204)
	default:
		reply(404, map[string]string{"id": "not_found", "message": "no route"})
	}
}

// tokenFile writes a token to a 0600 file and returns its path.
func tokenFileFor(t *testing.T, tok string) string {
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(tok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
