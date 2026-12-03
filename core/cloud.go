package core

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Felhős hozzáférés (OneDrive / SharePoint, Microsoft 365 üzleti előfizetés).
//
// A program nem egy felhasználó nevében jelentkezik be, hanem mint „alkalmazás”: a tulajdonos
// a saját céges fiókjában regisztrálja, és EGYETLEN mappára ad neki jogot
// (Files.SelectedOperations.Selected). Az alkalmazás titkos kulcsa a tulajdonosnál és azoknál
// van, akiknek titkosítva átadta – a programban és a GitHubon nincs semmilyen kulcs.

// CloudAccess – egy felhős láda elérése.
type CloudAccess struct {
	Label    string `json:"cimke"`
	Tenant   string `json:"tenant"`
	AppID    string `json:"appId"`
	Secret   string `json:"secret"`
	Expires  string `json:"lejarat,omitempty"`
	DriveID  string `json:"driveId"`
	FolderID string `json:"folderId"`
	GalName  string `json:"galName"`
}

func (a *CloudAccess) valid() error {
	if a.Tenant == "" || a.AppID == "" || a.Secret == "" || a.DriveID == "" || a.FolderID == "" || a.GalName == "" {
		return errors.New("hiányos felhős beállítás (tenant, appId, secret, driveId, folderId, galName kell)")
	}
	if strings.ContainsAny(a.GalName, `/\:`) || !strings.HasSuffix(strings.ToLower(a.GalName), ".gal") {
		return errors.New("hibás ládanév a felhős beállításban")
	}
	return nil
}

// Key – a láda egyedi azonosítója a gépen (gyorsítótár-név).
func (a *CloudAccess) Key() string {
	s := sha256.Sum256([]byte(a.DriveID + "\x00" + a.FolderID + "\x00" + strings.ToLower(a.GalName)))
	return hex.EncodeToString(s[:8])
}

// ParseCloudJSON – a beállító szkript által készített realpassgal_alkalmazas.json beolvasása.
func ParseCloudJSON(raw []byte) (*CloudAccess, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	var a CloudAccess
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("a fájl nem olvasható: %w", err)
	}
	if err := a.valid(); err != nil {
		return nil, err
	}
	if a.Label == "" {
		a.Label = a.GalName
	}
	return &a, nil
}

// ---- Tárolás az adatok mappában (a tárolókulccsal titkosítva) ----

const (
	CloudFile = "felho.galdb"
	cloudAD   = "RealPassGAL v1 felhos-hozzaferesek"
)

type CloudStore []*CloudAccess

func LoadCloudStore(dir string, key []byte) (CloudStore, error) {
	var s CloudStore
	err := loadSealedJSON(filepath.Join(dir, CloudFile), key, cloudAD, &s)
	return s, err
}

func (s CloudStore) Save(dir string, key []byte, r io.Reader) error {
	return saveSealedJSON(filepath.Join(dir, CloudFile), key, cloudAD, s, r)
}

// Put – hozzáadja, vagy (azonos láda esetén) lecseréli.
func (s CloudStore) Put(a *CloudAccess) CloudStore {
	for i, x := range s {
		if x.Key() == a.Key() {
			s[i] = a
			return s
		}
	}
	return append(s, a)
}

// ---- Átadás partnernek: lezárva a címzett kulcsára, aláírva (e-mailben is küldhető) ----

const cloudxMagic = "RPGALFX1"

func (a *CloudAccess) ExportFor(me *Identity, to *PublicKey, rng io.Reader) ([]byte, error) {
	pt, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	eph, err := ecdh.X25519().GenerateKey(rng)
	if err != nil {
		return nil, err
	}
	shared, err := x25519(eph.Bytes(), to.X25519)
	if err != nil {
		return nil, err
	}
	defer wipe(shared)
	b := []byte(cloudxMagic)
	b = append(b, me.Public().FingerprintBytes()...)
	b = append(b, to.FingerprintBytes()...)
	b = append(b, eph.PublicKey().Bytes()...)
	key := hkdf32(shared, []byte(cloudxMagic), "RealPassGAL v1 felhos-atadas")
	defer wipe(key)
	ct, err := seal(key, pt, b, rng)
	wipe(pt)
	if err != nil {
		return nil, err
	}
	b = append(b, ct...)
	return append(b, me.Sign(b)...), nil
}

func ImportCloudAccess(raw []byte, me *Identity, partners []*PublicKey) (*CloudAccess, *PublicKey, error) {
	hl := len(cloudxMagic) + 16 + 16 + 32
	if len(raw) < hl+64 || string(raw[:len(cloudxMagic)]) != cloudxMagic {
		return nil, nil, errors.New("ez nem RealPassGAL felhős hozzáférés (.galfelho)")
	}
	p := len(cloudxMagic)
	senderFP, recipFP, ephPub := raw[p:p+16], raw[p+16:p+32], raw[p+32:p+64]
	if !bytes.Equal(recipFP, me.Public().FingerprintBytes()) {
		return nil, nil, errors.New("ez a felhős hozzáférés nem neked szól")
	}
	var sender *PublicKey
	for _, q := range partners {
		if bytes.Equal(q.FingerprintBytes(), senderFP) {
			sender = q
		}
	}
	if sender == nil {
		return nil, nil, errors.New("a küldő nincs a partnereid között – előbb importáld a nyilvános kulcsát")
	}
	body, sig := raw[:len(raw)-64], raw[len(raw)-64:]
	if !ed25519.Verify(ed25519.PublicKey(sender.Ed25519), body, sig) {
		return nil, nil, errors.New("az aláírás érvénytelen – a fájlt módosították")
	}
	shared, err := x25519(me.XPriv, ephPub)
	if err != nil {
		return nil, nil, err
	}
	defer wipe(shared)
	key := hkdf32(shared, []byte(cloudxMagic), "RealPassGAL v1 felhos-atadas")
	defer wipe(key)
	pt, err := open(key, body[hl:], body[:hl])
	if err != nil {
		return nil, nil, ErrCorrupt
	}
	defer wipe(pt)
	var a CloudAccess
	if err := json.Unmarshal(pt, &a); err != nil {
		return nil, nil, ErrCorrupt
	}
	if err := a.valid(); err != nil {
		return nil, nil, err
	}
	return &a, sender, nil
}

// ---- Microsoft Graph kliens (csak az alkalmazás saját kulcsával) ----

var (
	graphBase = "https://graph.microsoft.com/v1.0"
	loginBase = "https://login.microsoftonline.com"
)

// ErrCloudConflict – a felhőben lévő láda megváltozott, amióta letöltöttük.
var ErrCloudConflict = errors.New("a felhőben lévő láda közben megváltozott")

type Cloud struct {
	A   *CloudAccess
	hc  *http.Client
	tok string
	exp time.Time
}

type RemoteItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ETag        string `json:"eTag"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"@microsoft.graph.downloadUrl"`
}

func NewCloud(a *CloudAccess) *Cloud {
	return &Cloud{A: a, hc: &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   20 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	}}}
}

// CloudIdleTimeout – ha ennyi ideig egyetlen bájt sem megy át (se fel, se le), a kérés
// megszakad hibával. Így megszakadt vagy hiányzó internetnél a program nem akad el.
var CloudIdleTimeout = 45 * time.Second

// do – minden felhős kérés ezen megy át: tétlenségi őrrel (CloudIdleTimeout).
func (c *Cloud) do(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	t := time.AfterFunc(CloudIdleTimeout, cancel)
	if req.Body != nil {
		req.Body = &idleBody{r: req.Body, t: t}
	}
	resp, err := c.hc.Do(req.WithContext(ctx))
	if err != nil {
		t.Stop()
		cancel()
		if ctx.Err() != nil {
			return nil, errors.New("a felhő nem válaszol (lassú vagy megszakadt az internet)")
		}
		return nil, err
	}
	t.Reset(CloudIdleTimeout)
	resp.Body = &idleBody{r: resp.Body, t: t, cancel: cancel}
	return resp, nil
}

type idleBody struct {
	r      io.ReadCloser
	t      *time.Timer
	cancel context.CancelFunc
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if n > 0 {
		b.t.Reset(CloudIdleTimeout)
	}
	return n, err
}

func (b *idleBody) Close() error {
	err := b.r.Close()
	if b.cancel != nil {
		b.t.Stop()
		b.cancel()
	}
	return err
}

func (c *Cloud) get(u string) (*http.Response, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	return c.do(req)
}

func (c *Cloud) token() (string, error) {
	if c.tok != "" && time.Until(c.exp) > 2*time.Minute {
		return c.tok, nil
	}
	form := url.Values{
		"client_id":     {c.A.AppID},
		"client_secret": {c.A.Secret},
		"scope":         {"https://graph.microsoft.com/.default"},
		"grant_type":    {"client_credentials"},
	}
	req, err := http.NewRequest("POST", loginBase+"/"+url.PathEscape(c.A.Tenant)+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.do(req)
	if err != nil {
		return "", netErr(err)
	}
	defer resp.Body.Close()
	var r struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		Desc        string `json:"error_description"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r)
	if resp.StatusCode != 200 || r.AccessToken == "" {
		if strings.Contains(r.Desc, "AADSTS7000222") || strings.Contains(r.Desc, "expired") {
			return "", errors.New("a felhős kulcs lejárt – kérj újat a láda tulajdonosától")
		}
		if r.Error == "invalid_client" || r.Error == "unauthorized_client" {
			return "", errors.New("a felhős kulcsot visszavonták vagy hibás – kérj újat a láda tulajdonosától")
		}
		return "", fmt.Errorf("felhős bejelentkezés: %s %s", resp.Status, r.Error)
	}
	c.tok, c.exp = r.AccessToken, time.Now().Add(time.Duration(r.ExpiresIn)*time.Second)
	return c.tok, nil
}

func netErr(err error) error {
	return fmt.Errorf("nincs kapcsolat a felhővel (van internet?): %w", err)
}

// call – Graph-kérés az alkalmazás jogaival.
func (c *Cloud) call(method, path string, body io.Reader, hdr map[string]string) (*http.Response, error) {
	t, err := c.token()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(method, graphBase+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+t)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, netErr(err)
	}
	return resp, nil
}

func graphErr(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var e struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	json.Unmarshal(b, &e)
	switch resp.StatusCode {
	case 401, 403:
		return errors.New("a felhő megtagadta a hozzáférést (a mappára adott jogot visszavonták?)")
	case 404:
		return errors.New("a felhős mappa nem található (áthelyezték vagy törölték?)")
	}
	if e.Error.Message != "" {
		return fmt.Errorf("felhő: %s (%s)", e.Error.Message, resp.Status)
	}
	return fmt.Errorf("felhő: %s", resp.Status)
}

func (c *Cloud) itemPath(name string) string {
	return "/drives/" + url.PathEscape(c.A.DriveID) + "/items/" + url.PathEscape(c.A.FolderID) + ":/" + url.PathEscape(name) + ":"
}

// Item – a mappában lévő fájl adatai; nil, ha nincs ilyen.
func (c *Cloud) Item(name string) (*RemoteItem, error) {
	resp, err := c.call("GET", c.itemPath(name), nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		var e struct {
			Error struct{ Code string } `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		json.Unmarshal(b, &e)
		if e.Error.Code == "itemNotFound" {
			return nil, nil
		}
		return nil, errors.New("a felhős mappa nem található (áthelyezték vagy törölték?)")
	}
	if resp.StatusCode != 200 {
		return nil, graphErr(resp)
	}
	var it RemoteItem
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&it); err != nil {
		return nil, err
	}
	return &it, nil
}

// GetSmall – kis fájl (pl. .lock) tartalma; nil, ha nincs.
func (c *Cloud) GetSmall(name string) ([]byte, error) {
	it, err := c.Item(name)
	if err != nil || it == nil {
		return nil, err
	}
	resp, err := c.get(it.DownloadURL)
	if err != nil {
		return nil, netErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, graphErr(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// PutSmall – kis fájl feltöltése (felülírja, ha van).
func (c *Cloud) PutSmall(name string, data []byte) error {
	resp, err := c.call("PUT", c.itemPath(name)+"/content", bytes.NewReader(data), map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return graphErr(resp)
	}
	return nil
}

// Delete – fájl törlése; ha nincs, az sem hiba.
func (c *Cloud) Delete(name string) error {
	it, err := c.Item(name)
	if err != nil || it == nil {
		return err
	}
	resp, err := c.call("DELETE", "/drives/"+url.PathEscape(c.A.DriveID)+"/items/"+url.PathEscape(it.ID), nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 && resp.StatusCode != 404 {
		return graphErr(resp)
	}
	return nil
}

// Download – a láda letöltése; megszakadás esetén onnan folytatja, ahol abbamaradt.
func (c *Cloud) Download(it *RemoteItem, dst string, p ProgressFunc) error {
	tmp := dst + ".letoltes"
	f, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	have, _ := f.Seek(0, io.SeekEnd)
	if have > it.Size {
		f.Truncate(0)
		have = 0
		f.Seek(0, io.SeekStart)
	}
	url := it.DownloadURL
	for tries := 0; have < it.Size; {
		if url == "" { // a letöltési cím lejár: frissítjük
			fresh, err := c.Item(it.Name)
			if err != nil {
				return err
			}
			if fresh == nil || fresh.ETag != it.ETag {
				return ErrCloudConflict
			}
			url = fresh.DownloadURL
		}
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
		resp, err := c.do(req)
		if err == nil && resp.StatusCode != 206 && !(resp.StatusCode == 200 && have == 0) {
			if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
				url = ""
			}
			resp.Body.Close()
			err = fmt.Errorf("letöltés: %s", resp.Status)
		}
		if err != nil {
			if tries++; tries > 5 {
				return netErr(err)
			}
			time.Sleep(time.Duration(tries) * 2 * time.Second)
			continue
		}
		buf := make([]byte, 1<<20)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := f.Write(buf[:n]); werr != nil {
					resp.Body.Close()
					return werr
				}
				have += int64(n)
				tries = 0
				if p != nil && !p(have, it.Size) {
					resp.Body.Close()
					return errors.New("megszakítva")
				}
			}
			if rerr != nil {
				break
			}
		}
		resp.Body.Close()
	}
	if have != it.Size {
		return errors.New("a letöltött méret nem egyezik")
	}
	if err := f.Sync(); err != nil {
		return err
	}
	f.Close()
	os.Remove(dst)
	return os.Rename(tmp, dst)
}

// uploadChunk – 10 MiB (a Graph 320 KiB többszörösét kéri)
const uploadChunk = 32 * 320 * 1024

// Upload – a helyi láda feltöltése name néven. ifMatch: csak akkor írja felül, ha a felhőben
// lévő változat eTag-je ez (különben ErrCloudConflict). Ha ifMatch üres, új néven hozza létre
// (ütközéskor átnevezi). A felhőben lévő régi változat csak az utolsó darab után cserélődik.
func (c *Cloud) Upload(src, name, ifMatch string, p ProgressFunc) (*RemoteItem, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	behavior := "replace"
	if ifMatch == "" {
		behavior = "rename"
	}
	body := `{"item":{"@microsoft.graph.conflictBehavior":"` + behavior + `"}}`
	hdr := map[string]string{"Content-Type": "application/json"}
	if ifMatch != "" {
		hdr["If-Match"] = ifMatch
	}
	resp, err := c.call("POST", c.itemPath(name)+"/createUploadSession", strings.NewReader(body), hdr)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 412 || resp.StatusCode == 409 {
		resp.Body.Close()
		return nil, ErrCloudConflict
	}
	if resp.StatusCode != 200 {
		defer resp.Body.Close()
		return nil, graphErr(resp)
	}
	var sess struct {
		UploadURL string `json:"uploadUrl"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sess)
	resp.Body.Close()
	if sess.UploadURL == "" {
		return nil, errors.New("a felhő nem adott feltöltési címet")
	}
	total := st.Size()
	buf := make([]byte, uploadChunk)
	var off int64
	tries := 0
	for off < total {
		n, err := f.ReadAt(buf, off)
		if err != nil && err != io.EOF {
			return nil, err
		}
		req, _ := http.NewRequest("PUT", sess.UploadURL, bytes.NewReader(buf[:n]))
		req.ContentLength = int64(n)
		req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, off+int64(n)-1, total))
		resp, err := c.do(req)
		if err != nil || (resp.StatusCode >= 500 && resp.StatusCode != 501) {
			if resp != nil {
				resp.Body.Close()
			}
			if tries++; tries > 5 {
				if err == nil {
					err = errors.New(resp.Status)
				}
				return nil, netErr(err)
			}
			time.Sleep(time.Duration(tries) * 2 * time.Second)
			// hol tart a szerver? onnan folytatjuk
			if st, e2 := c.get(sess.UploadURL); e2 == nil {
				var s struct {
					Next []string `json:"nextExpectedRanges"`
				}
				json.NewDecoder(io.LimitReader(st.Body, 1<<20)).Decode(&s)
				st.Body.Close()
				if len(s.Next) > 0 {
					var from int64
					if _, e3 := fmt.Sscanf(s.Next[0], "%d-", &from); e3 == nil {
						off = from
					}
				}
			}
			continue
		}
		switch resp.StatusCode {
		case 202:
			resp.Body.Close()
			off += int64(n)
			tries = 0
			if p != nil && !p(off, total) {
				req, _ := http.NewRequest("DELETE", sess.UploadURL, nil)
				if r, e := c.do(req); e == nil {
					r.Body.Close()
				}
				return nil, errors.New("megszakítva")
			}
		case 200, 201:
			var it RemoteItem
			json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&it)
			resp.Body.Close()
			if p != nil {
				p(total, total)
			}
			return &it, nil
		case 409, 412:
			resp.Body.Close()
			return nil, ErrCloudConflict
		default:
			defer resp.Body.Close()
			return nil, graphErr(resp)
		}
	}
	return nil, errors.New("a feltöltés nem zárult le")
}

// ---- Helyi gyorsítótár ----

// CacheMeta – a gyorsítótárban lévő láda állapota (titkos adat nincs benne).
type CacheMeta struct {
	ETag    string `json:"etag"`    // a felhős változat, amiből a helyi származik
	Gen     uint64 `json:"gen"`     // a láda mentés-sorszáma letöltéskor / utolsó feltöltéskor
	Pending bool   `json:"pending"` // van feltöltetlen helyi változás
}

func CacheDir(dataDir string) string { return filepath.Join(dataDir, "gyorsitotar") }

func CachePath(dataDir string, a *CloudAccess) string {
	return filepath.Join(CacheDir(dataDir), a.Key()+".gal")
}

func LoadCacheMeta(galPath string) *CacheMeta {
	b, err := os.ReadFile(galPath + ".felho")
	if err != nil {
		return nil
	}
	var m CacheMeta
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

func SaveCacheMeta(galPath string, m *CacheMeta) error {
	b, _ := json.MarshalIndent(m, "", "  ")
	return writeFileAtomic(galPath+".felho", b)
}

// DropCache – a gyorsítótár törlése (a láda titkosított, de nem hagyjuk ott feleslegesen).
func DropCache(galPath string) {
	for _, s := range []string{"", ".felho", ".letoltes", ".lock", ".state"} {
		os.Remove(galPath + s)
	}
}

// PeekGeneration – a láda legnagyobb érvényes fejléc-sorszáma (kulcs nélkül).
func PeekGeneration(path string) uint64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	var best uint64
	for i := int64(0); i < 2; i++ {
		b := make([]byte, hdrLen)
		if _, err := f.ReadAt(b, i*HeaderSlot); err != nil {
			continue
		}
		if h, err := parseHeader2(b); err == nil && h.Generation%2 == uint64(i) && h.Generation > best {
			best = h.Generation
		}
	}
	return best
}

// PeekIdentity – a láda egyedi azonosítója és legnagyobb érvényes mentésszáma (kulcs nélkül,
// csak tájékoztató célra: a kezdőlap ebből ismeri fel ugyanannak a ládának a régi másolatait).
func PeekIdentity(path string) (uuid [16]byte, gen uint64, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	for i := int64(0); i < 2; i++ {
		b := make([]byte, hdrLen)
		if _, err := f.ReadAt(b, i*HeaderSlot); err != nil {
			continue
		}
		if h, err := parseHeader2(b); err == nil && h.Generation%2 == uint64(i) && (!ok || h.Generation > gen) {
			uuid, gen, ok = h.UUID, h.Generation, true
		}
	}
	return
}
