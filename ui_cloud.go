//go:build windows

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"

	"realpassgal/core"
)

// ---- Felhős láda: a felcsatolás idejére a helyi (titkosított) gyorsítótárban dolgozunk ----

type cloudMount struct {
	cl       *core.Cloud
	a        *core.CloudAccess
	mu       sync.Mutex
	meta     *core.CacheMeta
	lastLock []byte // az utoljára feltöltött saját foglalás
}

func (cm *cloudMount) lockName() string { return cm.a.GalName + ".lock" }

// pushLock – a helyi foglalás feltöltése a felhőbe (a másik gép onnan látja).
func (cm *cloudMount) pushLock(path string) error {
	b, err := os.ReadFile(core.LockPath(path))
	if err != nil {
		return err
	}
	if err := cm.cl.PutSmall(cm.lockName(), b); err != nil {
		return err
	}
	cm.mu.Lock()
	cm.lastLock = b
	cm.mu.Unlock()
	return nil
}

// heartbeat – életjel a felhőbe; ha közben más foglalása került oda, hibát ad.
// Hálózati hibánál csendben marad (a következő körben újra próbálja).
func (cm *cloudMount) heartbeat(path string) error {
	remote, err := cm.cl.GetSmall(cm.lockName())
	if err != nil {
		return nil
	}
	cm.mu.Lock()
	last := cm.lastLock
	cm.mu.Unlock()
	if remote != nil && !bytes.Equal(remote, last) {
		return errors.New("a felhőben más vette át a láda foglalását")
	}
	cm.pushLock(path)
	return nil
}

// dropLock – a saját foglalás törlése a felhőből (csak ha még a miénk). Hibát ad vissza,
// ha nem sikerült – ezt a felhasználónak látnia kell.
func (cm *cloudMount) dropLock() error {
	remote, err := cm.cl.GetSmall(cm.lockName())
	if err != nil {
		return err
	}
	cm.mu.Lock()
	last := cm.lastLock
	cm.mu.Unlock()
	if remote == nil || !bytes.Equal(remote, last) {
		return nil // nincs, vagy már nem a miénk: nem nyúlunk hozzá
	}
	return cm.cl.Delete(cm.lockName())
}

// releaseCloudLock – foglalás feloldása; ha a felhőben nem sikerült, szól.
func (u *mainUI) releaseCloudLock(cm *cloudMount, path string) {
	core.ReleaseLock(path)
	err := runWithProgress(u.mw, "A foglalás feloldása a felhőben…", func(core.ProgressFunc) error { return cm.dropLock() })
	if err != nil {
		errBox(u.mw, "A láda rendben elmentve, de a foglalást („"+cm.lockName()+"”) nem tudtam törölni a felhőből.\n"+
			"30 perc múlva magától elavul; vagy töröld kézzel a felhős mappából.", err)
	}
}

// markPending – helyi mentés történt: feltöltésre vár (áramszünet után is tudjuk).
func (cm *cloudMount) markPending(path string) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if !cm.meta.Pending {
		cm.meta.Pending = true
		core.SaveCacheMeta(path, cm.meta)
	}
}

func (u *mainUI) loadCloud() core.CloudStore {
	s, err := core.LoadCloudStore(u.dir, u.me.StorageKey)
	if err != nil {
		errBox(u.mw, "A felhős hozzáférések fájlja sérült.", err)
	}
	return s
}

func (u *mainUI) saveCloud(s core.CloudStore) bool {
	rng, err := core.NewRNG(u.me.Reserve)
	if err == nil {
		err = s.Save(u.dir, u.me.StorageKey, rng)
	}
	if err != nil {
		errBox(u.mw, "A felhős hozzáférés mentése nem sikerült.", err)
		return false
	}
	return true
}

// chooseCloud – felhős láda választása (és meghajtóbetű, ha letter != nil).
func (u *mainUI) chooseCloud(title string, letter *string, ro *bool) *core.CloudAccess {
	s := u.loadCloud()
	if len(s) == 0 {
		infoBox(u.mw, "Még nincs felhős ládád.\n\nHa a láda a tiéd: Konténer fül → „Felhős kapcsolat beállítása…”.\n"+
			"Ha valaki más ládája: kérd el tőle a felhős hozzáférést (.galfelho fájl), majd „Felhős hozzáférés átvétele…”.")
		return nil
	}
	names := []string{}
	for _, a := range s {
		names = append(names, a.Label+"   ("+a.GalName+")")
	}
	letters := freeLetters()
	if letter != nil && len(letters) == 0 {
		errBox(u.mw, "Nincs szabad meghajtóbetű.", nil)
		return nil
	}
	st := u.loadSettings()
	pick := func(i int) int {
		if i >= 0 && i < len(s) {
			if l, ok := st.Letters["felho:"+s[i].Key()]; ok {
				for j, x := range letters {
					if x == l {
						return j
					}
				}
			}
		}
		return 0
	}
	var (
		dlg      *walk.Dialog
		cb       *walk.ComboBox
		lcb      *walk.ComboBox
		rocb     *walk.CheckBox
		okPB, cc *walk.PushButton
	)
	var chosen *core.CloudAccess
	children := []Widget{
		Label{Text: "Felhős láda:"},
		ComboBox{AssignTo: &cb, Model: names, CurrentIndex: 0, OnCurrentIndexChanged: func() {
			if lcb != nil {
				lcb.SetCurrentIndex(pick(cb.CurrentIndex()))
			}
		}},
	}
	if letter != nil {
		children = append(children,
			Label{Text: "Meghajtóbetű:"},
			ComboBox{AssignTo: &lcb, Model: letters, CurrentIndex: pick(0)},
			CheckBox{AssignTo: &rocb, ColumnSpan: 2, Text: "Csak olvasásra (semmit nem lehet módosítani)"})
	}
	children = append(children, Composite{ColumnSpan: 2, Layout: HBox{MarginsZero: true}, Children: []Widget{
		HSpacer{},
		PushButton{AssignTo: &okPB, Text: "OK", OnClicked: func() {
			if i := cb.CurrentIndex(); i >= 0 {
				chosen = s[i]
				if letter != nil {
					*letter, *ro = lcb.Text(), rocb.Checked()
				}
				dlg.Accept()
			}
		}},
		PushButton{AssignTo: &cc, Text: "Mégse", OnClicked: func() { dlg.Cancel() }},
	}})
	if res, err := (Dialog{AssignTo: &dlg, Title: title, DefaultButton: &okPB, CancelButton: &cc,
		MinSize: Size{Width: 520, Height: 160}, Layout: Grid{Columns: 2}, Children: children}).Run(u.mw); err != nil || res != walk.DlgCmdOK {
		return nil
	}
	return chosen
}

// cloudMountDialog – Felcsatolás a felhőből.
func (u *mainUI) cloudMountDialog() {
	if u.bg != nil {
		infoBox(u.mw, "Előbb megvárom, amíg az előző láda felkerül a felhőbe ("+u.bg.label+").")
		return
	}
	if u.mnt != nil {
		infoBox(u.mw, "Már fel van csatolva egy konténer ("+u.mnt.letter+":). Előbb csatold le.")
		return
	}
	if !winfspInstalled() {
		errBox(u.mw, "A felcsatoláshoz telepíteni kell a WinFsp-t (ingyenes): https://winfsp.dev/rel/", nil)
		return
	}
	var letter string
	var ro bool
	a := u.chooseCloud("Felcsatolás a felhőből", &letter, &ro)
	if a == nil {
		return
	}
	u.cloudOpen(a, letter, ro)
}

// cloudOpen – a felhős láda letöltése és felcsatolása (kezdőlapról és a Haladó nézetből is).
func (u *mainUI) cloudOpen(a *core.CloudAccess, letter string, ro bool) {
	cl := core.NewCloud(a)
	path := core.CachePath(u.dir, a)
	os.MkdirAll(filepath.Dir(path), 0700)

	var it *core.RemoteItem
	err := runWithProgress(u.mw, "Kapcsolódás a felhőhöz…", func(core.ProgressFunc) error {
		var e error
		it, e = cl.Item(a.GalName)
		return e
	})
	if err == nil && it == nil {
		err = errors.New("a láda (" + a.GalName + ") nincs a felhős mappában")
	}
	if err != nil {
		errBox(u.mw, "A felhős láda nem érhető el.", err)
		return
	}

	// függő (feltöltetlen) helyi változás?
	meta := core.LoadCacheMeta(path)
	if _, e := os.Stat(path); e != nil {
		meta = nil
	}
	if meta != nil && meta.Pending && meta.ETag != it.ETag {
		// közben a felhőben is változott: a miénket külön néven mentjük, hogy semmi ne vesszen el
		if !u.uploadConflictCopy(cl, a, path) {
			return
		}
		core.DropCache(path)
		meta = nil
	}
	if meta == nil || meta.ETag != it.ETag {
		core.DropCache(path)
		err = runWithProgress(u.mw, "A láda letöltése a felhőből…", func(p core.ProgressFunc) error {
			return cl.Download(it, path, p)
		})
		if err != nil {
			errBox(u.mw, "A letöltés nem sikerült (újrapróbáláskor onnan folytatja, ahol abbamaradt).", err)
			return
		}
		meta = &core.CacheMeta{ETag: it.ETag, Gen: core.PeekGeneration(path)}
		core.SaveCacheMeta(path, meta)
	}

	// a felhőben lévő foglalás tükrözése a helyi gyorsítótár mellé – így ugyanaz a
	// foglalás-kezelés dönt, mint a helyi ládánál
	var remote []byte
	err = runWithProgress(u.mw, "A foglalás ellenőrzése a felhőben…", func(core.ProgressFunc) error {
		var e error
		remote, e = cl.GetSmall(a.GalName + ".lock")
		return e
	})
	if err != nil {
		errBox(u.mw, "A felhős foglalás nem olvasható.", err)
		return
	}
	if remote != nil {
		os.WriteFile(core.LockPath(path), remote, 0600)
	} else {
		os.Remove(core.LockPath(path))
	}
	u.mountPath(path, letter, ro, &cloudMount{cl: cl, a: a, meta: meta})
}

// cloudFinish – lecsatolás után: ha változott, visszatöltés a HÁTTÉRBEN; utána a gépen
// nem marad semmi (a gyorsítótár törlődik). Csak feltöltetlen változás marad meg a gépen.
func (u *mainUI) cloudFinish(cm *cloudMount, path string, ro bool) {
	if ro {
		core.DropCache(path)
		return
	}
	changed := cm.meta.Pending || core.PeekGeneration(path) != cm.meta.Gen
	if !changed {
		u.releaseCloudLock(cm, path)
		core.DropCache(path)
		return
	}
	cm.markPending(path)
	u.startBgUpload(cm, path)
}

// bgUpload – a háttérben futó visszatöltés állapota.
type bgUpload struct {
	label string
	pct   int
}

func (u *mainUI) startBgUpload(cm *cloudMount, path string) {
	b := &bgUpload{label: cm.a.Label}
	u.bg = b
	u.refreshMountState()
	go func() {
		// ha közben más vette át a foglalást, a felhőben lévőt nem írjuk felül
		conflict := false
		if remote, err := cm.cl.GetSmall(cm.lockName()); err == nil && remote != nil {
			cm.mu.Lock()
			conflict = !bytes.Equal(remote, cm.lastLock)
			cm.mu.Unlock()
		}
		var nit *core.RemoteItem
		var err error
		if !conflict {
			last := -1
			nit, err = cm.cl.Upload(path, cm.a.GalName, cm.meta.ETag, func(done, total int64) bool {
				if pct := int(done * 100 / max(total, 1)); pct != last {
					last = pct
					u.mw.Synchronize(func() { b.pct = pct; u.refreshMountState() })
				}
				return true
			})
		}
		u.mw.Synchronize(func() {
			u.bg = nil
			switch {
			case conflict || errors.Is(err, core.ErrCloudConflict):
				if u.uploadConflictCopy(cm.cl, cm.a, path) {
					u.releaseCloudLock(cm, path)
					core.DropCache(path)
				}
			case err == nil:
				cm.meta.ETag, cm.meta.Pending = nit.ETag, false
				u.releaseCloudLock(cm, path)
				core.DropCache(path)
			default:
				errBox(u.mw, "A visszatöltés most nem sikerült. A változásaid megvannak a gépeden (titkosítva), és a "+
					"foglalásod a felhőben marad, hogy más ne kezdjen bele egy régebbi változatba.\n\n"+
					"Amint van internet: Konténer fül → „Függő feltöltés küldése”, vagy a program következő indításkor felajánlja.", err)
			}
			u.refreshMountState()
			if u.closeAfter {
				u.mw.Close()
			}
		})
	}()
}

// cloudUpload – feltöltés If-Match-csel; ütközéskor külön fájlba; hálózati hibánál függőben marad.
func (u *mainUI) cloudUpload(cm *cloudMount, path string) bool {
	// Ha közben más vette át a foglalást a felhőben (pl. a gépünk sokáig aludt), a felhőben
	// lévőt nem írjuk felül akkor sem, ha a láda még nem változott: a másik épp dolgozik rajta,
	// és az ő mentése a miénket írná felül. Ilyenkor a miénk külön fájlba kerül.
	if remote, err := cm.cl.GetSmall(cm.lockName()); err == nil && remote != nil {
		cm.mu.Lock()
		mine := bytes.Equal(remote, cm.lastLock)
		cm.mu.Unlock()
		if !mine {
			if u.uploadConflictCopy(cm.cl, cm.a, path) {
				core.ReleaseLock(path)
				core.DropCache(path)
			}
			return false
		}
	}
	var nit *core.RemoteItem
	err := runWithProgress(u.mw, "A láda visszatöltése a felhőbe…", func(p core.ProgressFunc) error {
		var e error
		nit, e = cm.cl.Upload(path, cm.a.GalName, cm.meta.ETag, p)
		return e
	})
	switch {
	case err == nil:
		cm.meta.ETag, cm.meta.Gen, cm.meta.Pending = nit.ETag, core.PeekGeneration(path), false
		u.releaseCloudLock(cm, path)
		core.DropCache(path) // a gépen nem marad nyom
		return true
	case errors.Is(err, core.ErrCloudConflict):
		if u.uploadConflictCopy(cm.cl, cm.a, path) {
			u.releaseCloudLock(cm, path)
			core.DropCache(path)
		}
		return false
	default:
		cm.markPending(path)
		errBox(u.mw, "A visszatöltés most nem sikerült. A változásaid megvannak a gépeden, és a foglalásod "+
			"a felhőben marad, hogy más ne kezdjen bele egy régebbi változatba.\n\n"+
			"Amint van internet: Konténer fül → „Függő feltöltés küldése”, vagy a program következő indításakor felajánlja.", err)
		return false
	}
}

// uploadConflictCopy – ütközéskor a helyi változatot külön néven teszi a felhőbe.
func (u *mainUI) uploadConflictCopy(cl *core.Cloud, a *core.CloudAccess, path string) bool {
	name := strings.TrimSuffix(a.GalName, ".gal") + " (" + u.me.Name + ", ütközés, " + time.Now().Format("2006-01-02 15-04") + ").gal"
	err := runWithProgress(u.mw, "A te változatod mentése külön fájlba…", func(p core.ProgressFunc) error {
		_, e := cl.Upload(path, name, "", p)
		return e
	})
	if err != nil {
		errBox(u.mw, "Az ütközési másolat feltöltése nem sikerült. A változataid megvannak a gépeden; próbáld újra később.", err)
		return false
	}
	infoBox(u.mw, "Közben valaki más is módosította a ládát a felhőben.\n\n"+
		"A felhőben lévőt NEM írtam felül. A te változatod külön fájlba került ugyanabba a mappába:\n"+name+
		"\n\nMindkettőt fel tudod csatolni, és átmásolhatod, ami kell.")
	return true
}

// cloudPending – függő feltöltések (pl. net nélküli lecsatolás után).
func (u *mainUI) cloudPending(ask bool) {
	if u.bg != nil {
		return
	}
	if u.mnt != nil {
		if !ask {
			infoBox(u.mw, "Előbb csatold le a felcsatolt ládát.")
		}
		return
	}
	found := false
	for _, a := range u.loadCloud() {
		path := core.CachePath(u.dir, a)
		meta := core.LoadCacheMeta(path)
		if meta == nil || !meta.Pending {
			continue
		}
		if _, e := os.Stat(path); e != nil {
			continue
		}
		found = true
		if ask && walk.MsgBox(u.mw, appTitle, "A(z) „"+a.Label+"” felhős ládában feltöltetlen változásaid vannak.\nFeltöltsem most?",
			walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
			continue
		}
		cm := &cloudMount{cl: core.NewCloud(a), a: a, meta: meta}
		if b, err := os.ReadFile(core.LockPath(path)); err == nil {
			cm.lastLock = b
		}
		u.startBgUpload(cm, path) // egyszerre egy; a többit a következő alkalommal
		return
	}
	if !found && !ask {
		infoBox(u.mw, "Nincs függő feltöltés.")
	}
}

// ---- Beállítás, átadás, átvétel ----

// cloudSetup – a tulajdonos: a beállító szkript JSON-jának beolvasása.
func (u *mainUI) cloudSetup() {
	fd := &walk.FileDialog{Title: "A beállító szkript által készített fájl (realpassgal_alkalmazas.json)",
		Filter: "Felhős beállítás (*.json)|*.json", InitialDirPath: core.DownloadsDir()}
	if ok, _ := fd.ShowOpen(u.mw); !ok {
		return
	}
	raw, err := os.ReadFile(fd.FilePath)
	var a *core.CloudAccess
	if err == nil {
		a, err = core.ParseCloudJSON(raw)
	}
	if err != nil {
		errBox(u.mw, "A beállítás nem olvasható.", err)
		return
	}
	if name, ok := askText(u.mw, "Felhős láda neve", "Adj nevet ennek a felhős ládának (pl. „Gabi – projekt”):", strings.TrimSuffix(a.GalName, ".gal")); ok && name != "" {
		a.Label = name
	}
	if !u.saveCloud(u.loadCloud().Put(a)) {
		return
	}
	msg := "A felhős kapcsolat elmentve, titkosítva az adatok mappádba."
	if walk.MsgBox(u.mw, appTitle, msg+"\n\nA beolvasott JSON-fájlban a titkos kulcs OLVASHATÓAN van benne.\n"+
		"Töröljem VÉGLEGESEN (nem a Lomtárba, hogy a kulcs ott se maradjon)?\n"+fd.FilePath+
		"\n\nIgen = végleges törlés\nNem = megtartom (később töröld kézzel)",
		walk.MsgBoxYesNo|walk.MsgBoxIconQuestion|walk.MsgBoxDefButton2) == walk.DlgCmdYes {
		if err := os.Remove(fd.FilePath); err != nil {
			errBox(u.mw, "A törlés nem sikerült – töröld kézzel.", err)
		}
	}
}

// cloudExport – a felhős hozzáférés megosztása egy partnernek (lezárva a kulcsára, e-mailben is küldhető).
func (u *mainUI) cloudExport() {
	a := u.chooseCloud("Felhős hozzáférés megosztása", nil, nil)
	if a == nil {
		return
	}
	p := u.choosePartner()
	if p == nil {
		return
	}
	rng, err := core.NewRNG(u.me.Reserve)
	var raw []byte
	if err == nil {
		raw, err = a.ExportFor(u.me, p, rng)
	}
	if err != nil {
		errBox(u.mw, "Az átadó fájl nem készült el.", err)
		return
	}
	fd := &walk.FileDialog{Title: "Hova mentsem?", Filter: "Felhős hozzáférés (*.galfelho)|*.galfelho",
		FilePath: filepath.Join(core.DownloadsDir(), strings.ReplaceAll(a.Label, " ", "_")+"_"+p.Name+".galfelho")}
	if ok, _ := fd.ShowSave(u.mw); !ok {
		return
	}
	path := fd.FilePath
	if !strings.HasSuffix(strings.ToLower(path), ".galfelho") {
		path += ".galfelho"
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		errBox(u.mw, "A mentés nem sikerült.", err)
		return
	}
	infoBox(u.mw, "Elmentve:\n"+path+"\n\nEz a fájl "+p.Name+" kulcsára van lezárva, és a te aláírásod van rajta: más nem tudja "+
		"kinyitni, ezért e-mailben is elküldheted. A ládához nem ad kulcsot, csak a felhős mappához – a ládát "+
		"továbbra is csak a kulcskönyvvel lehet kinyitni.\n\n"+p.Name+": Konténer fül → „Felhős hozzáférés átvétele…”.")
}

// cloudImport – felhős hozzáférés átvétele egy partnertől.
func (u *mainUI) cloudImport() {
	fd := &walk.FileDialog{Title: "Felhős hozzáférés (.galfelho)", Filter: "Felhős hozzáférés (*.galfelho)|*.galfelho",
		InitialDirPath: core.DownloadsDir()}
	if ok, _ := fd.ShowOpen(u.mw); !ok {
		return
	}
	raw, err := os.ReadFile(fd.FilePath)
	var a *core.CloudAccess
	var from *core.PublicKey
	if err == nil {
		a, from, err = core.ImportCloudAccess(raw, u.me, u.partners)
	}
	if err != nil {
		errBox(u.mw, "A felhős hozzáférés nem vehető át.", err)
		return
	}
	if !u.saveCloud(u.loadCloud().Put(a)) {
		return
	}
	infoBox(u.mw, "Átvéve "+from.Name+" felhős ládájának elérése: „"+a.Label+"”.\n\n"+
		"Felcsatolás: Konténer fül → „Felcsatolás a felhőből…”.\n(A ládához a kulcskönyv is kell, amit "+from.Name+" személyesen ad át.)")
	if walk.MsgBox(u.mw, appTitle, "Törölhetem az átadó fájlt? (Már nincs rá szükség.)\n"+fd.FilePath,
		walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == walk.DlgCmdYes {
		os.Remove(fd.FilePath)
	}
}
