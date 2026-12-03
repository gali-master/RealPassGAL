package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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

// fakeGraph – egyszerű Microsoft Graph utánzat egyetlen mappával.
type fakeGraph struct {
	mu      sync.Mutex
	files   map[string][]byte
	etag    map[string]int
	srv     *httptest.Server
	uploads map[string]*fakeUpload
	failPut int // ennyi feltöltési darab „szakad meg” (500)
}

type fakeUpload struct {
	name, ifMatch, behavior string
	data                    []byte
}

func newFakeGraph(t *testing.T) *fakeGraph {
	g := &fakeGraph{files: map[string][]byte{}, etag: map[string]int{}, uploads: map[string]*fakeUpload{}}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	graphBase, loginBase = g.srv.URL+"/v1.0", g.srv.URL+"/login"
	return g
}

func (g *fakeGraph) et(name string) string { return fmt.Sprintf("\"{E},%d\"", g.etag[name]) }

func (g *fakeGraph) item(w http.ResponseWriter, name string) {
	data, ok := g.files[name]
	if !ok {
		w.WriteHeader(404)
		w.Write([]byte(`{"error":{"code":"itemNotFound"}}`))
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"id": "id-" + name, "name": name, "eTag": g.et(name), "size": len(data),
		"@microsoft.graph.downloadUrl": g.srv.URL + "/dl/" + name})
}

func (g *fakeGraph) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/login/"):
		r.ParseForm()
		if r.Form.Get("client_secret") != "titok" {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		w.Write([]byte(`{"access_token":"T","expires_in":3600}`))
	case strings.HasPrefix(p, "/dl/"):
		name := strings.TrimPrefix(p, "/dl/")
		data := g.files[name]
		from := 0
		if rg := r.Header.Get("Range"); rg != "" {
			from, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.WriteHeader(206)
		}
		w.Write(data[from:])
	case strings.HasPrefix(p, "/up/"):
		id := strings.TrimPrefix(p, "/up/")
		u := g.uploads[id]
		if r.Method == "GET" {
			fmt.Fprintf(w, `{"nextExpectedRanges":["%d-"]}`, len(u.data))
			return
		}
		if r.Method == "DELETE" {
			delete(g.uploads, id)
			w.WriteHeader(204)
			return
		}
		if g.failPut > 0 {
			g.failPut--
			w.WriteHeader(500)
			return
		}
		var a, b, total int
		fmt.Sscanf(r.Header.Get("Content-Range"), "bytes %d-%d/%d", &a, &b, &total)
		body, _ := io.ReadAll(r.Body)
		if a != len(u.data) {
			w.WriteHeader(416)
			return
		}
		u.data = append(u.data, body...)
		if len(u.data) < total {
			w.WriteHeader(202)
			return
		}
		name := u.name
		if u.behavior == "rename" {
			if _, ok := g.files[name]; ok {
				name = strings.TrimSuffix(name, ".gal") + " 1.gal"
			}
		}
		g.files[name] = u.data
		g.etag[name]++
		delete(g.uploads, id)
		w.WriteHeader(201)
		g.item(w, name)
	case strings.HasPrefix(p, "/v1.0/drives/D/items/F:/"):
		if r.Header.Get("Authorization") != "Bearer T" {
			w.WriteHeader(401)
			return
		}
		rest := strings.TrimPrefix(p, "/v1.0/drives/D/items/F:/")
		name, op, _ := strings.Cut(rest, ":")
		switch {
		case op == "" && r.Method == "GET":
			g.item(w, name)
		case op == "/content" && r.Method == "PUT":
			b, _ := io.ReadAll(r.Body)
			g.files[name] = b
			g.etag[name]++
			w.WriteHeader(201)
			g.item(w, name)
		case op == "/createUploadSession":
			var req struct {
				Item map[string]string `json:"item"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			im := r.Header.Get("If-Match")
			if im != "" && im != g.et(name) {
				w.WriteHeader(412)
				return
			}
			id := strconv.Itoa(len(g.uploads) + 100)
			g.uploads[id] = &fakeUpload{name: name, ifMatch: im, behavior: req.Item["@microsoft.graph.conflictBehavior"]}
			fmt.Fprintf(w, `{"uploadUrl":"%s/up/%s"}`, g.srv.URL, id)
		default:
			w.WriteHeader(400)
		}
	case strings.HasPrefix(p, "/v1.0/drives/D/items/id-") && r.Method == "DELETE":
		delete(g.files, strings.TrimPrefix(p, "/v1.0/drives/D/items/id-"))
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func testAccess() *CloudAccess {
	return &CloudAccess{Label: "Gabi", Tenant: "t", AppID: "a", Secret: "titok", DriveID: "D", FolderID: "F", GalName: "titkos_Gabi.gal"}
}

func TestCloudLetoltesFeltoltesUtkozes(t *testing.T) {
	g := newFakeGraph(t)
	orig := bytes.Repeat([]byte("REALPASSGAL-"), 3_000_000) // ~36 MB: több feltöltési darab
	g.files["titkos_Gabi.gal"] = orig
	g.etag["titkos_Gabi.gal"] = 1
	c := NewCloud(testAccess())
	dir := t.TempDir()
	local := filepath.Join(dir, "cache.gal")

	it, err := c.Item("titkos_Gabi.gal")
	if err != nil || it == nil || it.Size != int64(len(orig)) {
		t.Fatal(it, err)
	}
	if err := c.Download(it, local, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(local)
	if !bytes.Equal(got, orig) {
		t.Fatal("a letöltött tartalom eltér")
	}
	// módosítás, feltöltés megszakadó darabokkal (folytatás)
	got[5] = 'X'
	os.WriteFile(local, got, 0600)
	g.failPut = 2
	nit, err := c.Upload(local, "titkos_Gabi.gal", it.ETag, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(g.files["titkos_Gabi.gal"], got) || nit.ETag == it.ETag {
		t.Fatal("a feltöltött tartalom eltér, vagy nem változott az eTag")
	}
	// régi eTag-gel: ütközés, a felhőben lévő NEM íródik felül
	if _, err := c.Upload(local, "titkos_Gabi.gal", it.ETag, nil); err != ErrCloudConflict {
		t.Fatal("ütközést kellett volna jelezni:", err)
	}
	// ütközési másolat új néven
	if _, err := c.Upload(local, "titkos_Gabi (Gabi, utkozes).gal", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := g.files["titkos_Gabi (Gabi, utkozes).gal"]; !ok {
		t.Fatal("nincs ütközési másolat")
	}
}

func TestCloudKisFajlokEsHibak(t *testing.T) {
	newFakeGraph(t)
	c := NewCloud(testAccess())
	if b, err := c.GetSmall("titkos_Gabi.gal.lock"); err != nil || b != nil {
		t.Fatal("nem létező lock:", b, err)
	}
	if err := c.PutSmall("titkos_Gabi.gal.lock", []byte("lock")); err != nil {
		t.Fatal(err)
	}
	if b, _ := c.GetSmall("titkos_Gabi.gal.lock"); string(b) != "lock" {
		t.Fatal("lock tartalom:", string(b))
	}
	if err := c.Delete("titkos_Gabi.gal.lock"); err != nil {
		t.Fatal(err)
	}
	if b, _ := c.GetSmall("titkos_Gabi.gal.lock"); b != nil {
		t.Fatal("nem törlődött")
	}
	a := testAccess()
	a.Secret = "rossz"
	if _, err := NewCloud(a).Item("x.gal"); err == nil || !strings.Contains(err.Error(), "visszavonták") {
		t.Fatal("rossz kulcsra érthető hibát kell adni:", err)
	}
}

func TestCloudAtadasEsTarolas(t *testing.T) {
	r, _ := NewRNG()
	gal, gabi, mallory := mk(t, "Gal"), mk(t, "Gabi"), mk(t, "Mallory")
	a := testAccess()
	raw, err := a.ExportFor(gal, gabi.Public(), r)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("titok")) {
		t.Fatal("a titkos kulcs olvashatóan benne van az átadó fájlban")
	}
	got, from, err := ImportCloudAccess(raw, gabi, []*PublicKey{gal.Public()})
	if err != nil || got.Secret != "titok" || from.Name != "Gal" {
		t.Fatal(got, from, err)
	}
	if _, _, err := ImportCloudAccess(raw, mallory, []*PublicKey{gal.Public()}); err == nil {
		t.Fatal("más is kinyitotta")
	}
	bad := append([]byte(nil), raw...)
	bad[len(bad)-100] ^= 1
	if _, _, err := ImportCloudAccess(bad, gabi, []*PublicKey{gal.Public()}); err == nil {
		t.Fatal("módosított fájlt elfogadott")
	}
	dir := t.TempDir()
	s := CloudStore{}.Put(got).Put(got)
	if len(s) != 1 {
		t.Fatal("duplikált")
	}
	if err := s.Save(dir, gabi.StorageKey, r); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, CloudFile)); bytes.Contains(b, []byte("titok")) {
		t.Fatal("a tárolt kulcs nincs titkosítva")
	}
	s2, err := LoadCloudStore(dir, gabi.StorageKey)
	if err != nil || len(s2) != 1 || s2[0].Secret != "titok" {
		t.Fatal(s2, err)
	}
	// a beállító szkript JSON-ja (BOM-mal)
	js := []byte("\xef\xbb\xbf{\"tenant\":\"t\",\"appId\":\"a\",\"secret\":\"s\",\"lejarat\":\"2028-12-02\",\"driveId\":\"D\",\"folderId\":\"F\",\"galName\":\"titkos_Gabi.gal\"}")
	if p, err := ParseCloudJSON(js); err != nil || p.Label != "titkos_Gabi.gal" {
		t.Fatal(p, err)
	}
	if _, err := ParseCloudJSON([]byte(`{"tenant":"t"}`)); err == nil {
		t.Fatal("hiányos JSON-t elfogadott")
	}
}

// Nem válaszoló felhő (pl. megszakadt internet): a kérés nem akadhat el, hibát kell adnia.
func TestCloudNemValaszol(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-stop
	}))
	defer srv.Close()
	defer close(stop)
	ob, ol, oi := graphBase, loginBase, CloudIdleTimeout
	graphBase, loginBase, CloudIdleTimeout = srv.URL+"/v1.0", srv.URL+"/login", 300*time.Millisecond
	defer func() { graphBase, loginBase, CloudIdleTimeout = ob, ol, oi }()

	start := time.Now()
	_, err := NewCloud(testAccess()).Item("x.gal")
	if err == nil {
		t.Fatal("hibát vártam")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("túl sokáig várt: %v", d)
	}
}
