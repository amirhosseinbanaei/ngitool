package dns

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDO is a tiny DigitalOcean: domains and their records.
type fakeDO struct {
	mu      sync.Mutex
	token   string
	domains map[string]bool
	records map[string][]doRecord // zone → records (relative names)
	next    int
	calls   []string
}

func newFakeDO(t *testing.T, token string, zones ...string) (*fakeDO, *httptest.Server) {
	f := &fakeDO{token: token, domains: map[string]bool{}, records: map[string][]doRecord{}, next: 100}
	for _, z := range zones {
		f.domains[z] = true
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeDO) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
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
	switch {
	case r.URL.Path == "/account":
		reply(200, map[string]any{"account": map[string]string{"status": "active"}})
	case len(parts) == 1 && parts[0] == "domains":
		var ds []map[string]string
		for d := range f.domains {
			ds = append(ds, map[string]string{"name": d})
		}
		reply(200, map[string]any{"domains": ds, "links": map[string]any{}})
	case len(parts) == 2 && parts[0] == "domains":
		if !f.domains[parts[1]] {
			reply(404, map[string]string{"id": "not_found", "message": "The resource you were accessing could not be found."})
			return
		}
		reply(200, map[string]any{"domain": map[string]string{"name": parts[1]}})
	case len(parts) >= 3 && parts[0] == "domains" && parts[2] == "records":
		zone := parts[1]
		if !f.domains[zone] {
			reply(404, map[string]string{"id": "not_found", "message": "not found"})
			return
		}
		switch {
		case r.Method == http.MethodGet:
			name, typ := r.URL.Query().Get("name"), r.URL.Query().Get("type")
			var out []doRecord
			for _, rec := range f.records[zone] {
				if (name == "" || Absolute(rec.Name, zone) == name) && (typ == "" || rec.Type == typ) {
					out = append(out, rec)
				}
			}
			reply(200, map[string]any{"domain_records": out})
		case r.Method == http.MethodPost:
			var rec doRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			f.next++
			rec.ID = f.next
			f.records[zone] = append(f.records[zone], rec)
			reply(201, map[string]any{"domain_record": rec})
		case r.Method == http.MethodPut && len(parts) == 4:
			var rec doRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			id, _ := strconv.Atoi(parts[3])
			for i := range f.records[zone] {
				if f.records[zone][i].ID == id {
					f.records[zone][i].Data = rec.Data
				}
			}
			reply(200, map[string]any{})
		case r.Method == http.MethodDelete && len(parts) == 4:
			id, _ := strconv.Atoi(parts[3])
			keep := f.records[zone][:0]
			for _, rec := range f.records[zone] {
				if rec.ID != id {
					keep = append(keep, rec)
				}
			}
			f.records[zone] = keep
			w.WriteHeader(204)
		}
	default:
		reply(404, map[string]string{"id": "not_found", "message": "no route"})
	}
}

// fakeHZ is a tiny Hetzner Cloud DNS: zones and rrsets.
type fakeHZ struct {
	mu     sync.Mutex
	token  string
	zones  map[string]int64             // name → id
	rrsets map[int64]map[string]hzRRSet // zone id → "name/TYPE" → rrset
	calls  []string
	locked int // the next N changes answer 423 locked
	polls  int // GET /actions/{id} calls
}

func newFakeHZ(t *testing.T, token string, zones ...string) (*fakeHZ, *httptest.Server) {
	f := &fakeHZ{token: token, zones: map[string]int64{}, rrsets: map[int64]map[string]hzRRSet{}}
	for i, z := range zones {
		f.zones[z] = int64(1000 + i)
		f.rrsets[int64(1000+i)] = map[string]hzRRSet{}
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeHZ) zone(idOrName string) (int64, bool) {
	if id, ok := f.zones[idOrName]; ok {
		return id, true
	}
	n, err := strconv.ParseInt(idOrName, 10, 64)
	if err != nil {
		return 0, false
	}
	_, ok := f.rrsets[n]
	return n, ok
}

func (f *fakeHZ) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	notFound := func() {
		reply(404, map[string]any{"error": map[string]string{"code": "not_found", "message": "not found"}})
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		reply(401, map[string]any{"error": map[string]string{"code": "unauthorized", "message": "unable to authenticate"}})
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if parts[0] == "actions" && len(parts) == 2 && r.Method == http.MethodGet {
		f.polls++
		reply(200, map[string]any{"action": map[string]any{"id": 1, "status": "success"}})
		return
	}
	if r.Method != http.MethodGet && f.locked > 0 {
		f.locked--
		reply(423, map[string]any{"error": map[string]string{"code": "locked", "message": "another action is running"}})
		return
	}
	if parts[0] != "zones" {
		notFound()
		return
	}
	if len(parts) == 1 {
		var zs []hzZone
		for n, id := range f.zones {
			zs = append(zs, hzZone{ID: id, Name: n})
		}
		reply(200, map[string]any{"zones": zs, "meta": map[string]any{"pagination": map[string]any{"next_page": nil}}})
		return
	}
	id, ok := f.zone(parts[1])
	if !ok {
		notFound()
		return
	}
	if len(parts) == 2 {
		for n, zid := range f.zones {
			if zid == id {
				reply(200, map[string]any{"zone": hzZone{ID: id, Name: n}})
			}
		}
		return
	}
	sets := f.rrsets[id]
	action := map[string]any{"action": map[string]any{"id": 1, "status": "running"}}
	switch {
	case len(parts) == 3 && r.Method == http.MethodPost:
		var rs hzRRSet
		_ = json.NewDecoder(r.Body).Decode(&rs)
		sets[rs.Name+"/"+rs.Type] = rs
		reply(201, map[string]any{"rrset": rs, "action": action["action"]})
	case len(parts) == 5 && r.Method == http.MethodGet:
		rs, ok := sets[parts[3]+"/"+parts[4]]
		if !ok {
			notFound()
			return
		}
		reply(200, map[string]any{"rrset": rs})
	case len(parts) == 5 && r.Method == http.MethodDelete:
		delete(sets, parts[3]+"/"+parts[4])
		reply(201, action)
	case len(parts) == 7 && parts[5] == "actions":
		key := parts[3] + "/" + parts[4]
		rs := sets[key]
		var body struct {
			Records []hzValue `json:"records"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch parts[6] {
		case "set_records":
			rs.Records = body.Records
		case "add_records":
			rs.Records = append(rs.Records, body.Records...)
		case "remove_records":
			var keep []hzValue
			for _, v := range rs.Records {
				gone := false
				for _, b := range body.Records {
					gone = gone || b.Value == v.Value
				}
				if !gone {
					keep = append(keep, v)
				}
			}
			rs.Records = keep
		}
		sets[key] = rs
		reply(201, action)
	default:
		notFound()
	}
}

// Tests never wait for real: the fake's actions finish on the first poll.
func init() { hzSleep = func(context.Context, time.Duration) error { return nil } }
