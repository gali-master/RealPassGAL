//go:build windows

package main

// Kezdőlap: a napi használathoz csak ennyi kell – a ládák listája egy-egy nagy
// „Kinyitás” gombbal, és egy állapotsor, ami mindig megmondja, mi történik.
// Minden más (kulcsok, kulcskönyvek, beállítások) a Haladó nézetben van.

import (
	"bytes"
	"embed"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"

	"realpassgal/core"
)

//go:embed ikonok/*.png
var ikonFS embed.FS

var ikonok = map[string]*walk.Bitmap{}

func ikon(name string) *walk.Bitmap {
	if b, ok := ikonok[name]; ok {
		return b
	}
	raw, err := ikonFS.ReadFile("ikonok/" + name + ".png")
	if err != nil {
		return nil
	}
	im, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b, err := walk.NewBitmapFromImageForDPI(im, 96)
	if err != nil {
		return nil
	}
	ikonok[name] = b
	return b
}

// Színek (modern, letisztult)
var (
	szinHatter    = walk.RGB(248, 250, 252)
	szinKartya    = walk.RGB(255, 255, 255)
	szinKeret     = walk.RGB(226, 232, 240)
	szinCim       = walk.RGB(15, 23, 42)
	szinHalvany   = walk.RGB(100, 116, 139)
	szinZold      = walk.RGB(22, 163, 74)
	szinKek       = walk.RGB(37, 99, 235)
	szinNarancs   = walk.RGB(234, 88, 12)
	szinIndigo    = walk.RGB(79, 70, 229)
	szinSzurkeGmb = walk.RGB(203, 213, 225)
)

type homeItem struct {
	title, sub string
	path       string            // helyi láda
	cloud      *core.CloudAccess // felhős láda
	mounted    bool
}

type pill struct {
	text  string
	color walk.Color
	rect  walk.Rectangle // 96 DPI-s koordináták
	do    func()
}

// homeCard – egy kártya: ikon, cím, alcím, jobb oldalt színes gombok.
type homeCard struct {
	u      *mainUI
	w      *walk.CustomWidget
	icon   string
	title  string
	sub    string
	pills  []*pill
	accent walk.Color // bal oldali sáv színe (0 = nincs)
}

var (
	fontCim, fontAl, fontGomb, fontNagy *walk.Font
)

func homeFonts() {
	if fontCim != nil {
		return
	}
	fontCim, _ = walk.NewFont("Segoe UI", 13, walk.FontBold)
	fontAl, _ = walk.NewFont("Segoe UI", 10, 0)
	fontGomb, _ = walk.NewFont("Segoe UI", 11, walk.FontBold)
	fontNagy, _ = walk.NewFont("Segoe UI", 18, walk.FontBold)
}

func (c *homeCard) paint(cv *walk.Canvas, upd walk.Rectangle) error {
	homeFonts()
	b := c.w.ClientBoundsPixels()
	dpi := c.w.DPI()
	r := walk.RectangleTo96DPI(b, dpi)
	bg, _ := walk.NewSolidColorBrush(szinHatter)
	defer bg.Dispose()
	cv.FillRectangle(bg, r)
	card := walk.Rectangle{X: 2, Y: 4, Width: r.Width - 4, Height: r.Height - 8}
	brd, _ := walk.NewSolidColorBrush(szinKeret)
	defer brd.Dispose()
	cv.FillRoundedRectangle(brd, card, walk.Size{Width: 18, Height: 18})
	in := walk.Rectangle{X: card.X + 1, Y: card.Y + 1, Width: card.Width - 2, Height: card.Height - 2}
	wb, _ := walk.NewSolidColorBrush(szinKartya)
	defer wb.Dispose()
	cv.FillRoundedRectangle(wb, in, walk.Size{Width: 16, Height: 16})
	if c.accent != 0 {
		ab, _ := walk.NewSolidColorBrush(c.accent)
		cv.FillRoundedRectangle(ab, walk.Rectangle{X: in.X, Y: in.Y, Width: 6, Height: in.Height}, walk.Size{Width: 6, Height: 6})
		ab.Dispose()
	}
	x := in.X + 16
	if bm := ikon(c.icon); bm != nil {
		sz := 48
		cv.DrawImageStretched(bm, walk.Rectangle{X: x, Y: in.Y + (in.Height-sz)/2, Width: sz, Height: sz})
		x += sz + 14
	}
	// gombok jobbról balra
	right := in.X + in.Width - 14
	for i := len(c.pills) - 1; i >= 0; i-- {
		p := c.pills[i]
		bw := 24 + 9*len([]rune(p.text))
		if bw < 110 {
			bw = 110
		}
		p.rect = walk.Rectangle{X: right - bw, Y: in.Y + (in.Height-40)/2, Width: bw, Height: 40}
		pb, _ := walk.NewSolidColorBrush(p.color)
		cv.FillRoundedRectangle(pb, p.rect, walk.Size{Width: 20, Height: 20})
		pb.Dispose()
		cv.DrawText(p.text, fontGomb, walk.RGB(255, 255, 255), p.rect, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
		right -= bw + 10
	}
	textW := right - x - 6
	if textW < 40 {
		textW = 40
	}
	if c.sub == "" {
		cv.DrawText(c.title, fontCim, szinCim, walk.Rectangle{X: x, Y: in.Y, Width: textW, Height: in.Height},
			walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
	} else {
		cv.DrawText(c.title, fontCim, szinCim, walk.Rectangle{X: x, Y: in.Y + 12, Width: textW, Height: 28},
			walk.TextSingleLine|walk.TextEndEllipsis)
		cv.DrawText(c.sub, fontAl, szinHalvany, walk.Rectangle{X: x, Y: in.Y + 40, Width: textW, Height: in.Height - 46},
			walk.TextWordbreak|walk.TextEndEllipsis)
	}
	return nil
}

func (c *homeCard) click(x, y int, btn walk.MouseButton) {
	if btn != walk.LeftButton {
		return
	}
	dpi := c.w.DPI()
	pt := walk.PointTo96DPI(walk.Point{X: x, Y: y}, dpi)
	for _, p := range c.pills {
		if pt.X >= p.rect.X && pt.X < p.rect.X+p.rect.Width && pt.Y >= p.rect.Y && pt.Y < p.rect.Y+p.rect.Height {
			if p.do != nil {
				// később, az egéresemény után: a művelet újraépítheti a kártyákat (ezt is)
				c.u.mw.Synchronize(p.do)
			}
			return
		}
	}
}

func (c *homeCard) move(x, y int, _ walk.MouseButton) {
	dpi := c.w.DPI()
	pt := walk.PointTo96DPI(walk.Point{X: x, Y: y}, dpi)
	hand := false
	for _, p := range c.pills {
		if pt.X >= p.rect.X && pt.X < p.rect.X+p.rect.Width && pt.Y >= p.rect.Y && pt.Y < p.rect.Y+p.rect.Height {
			hand = true
		}
	}
	if hand {
		c.w.SetCursor(walk.CursorHand())
	} else {
		c.w.SetCursor(walk.CursorArrow())
	}
}

func (u *mainUI) addCard(parent walk.Container, c *homeCard, height int) {
	c.u = u
	CustomWidget{
		AssignTo:            &c.w,
		MinSize:             Size{Height: height},
		MaxSize:             Size{Height: height},
		InvalidatesOnResize: true,
		DoubleBuffering:     true,
		Paint:               c.paint,
		OnMouseUp:           c.click,
		OnMouseMove:         c.move,
	}.Create(NewBuilder(parent))
}

// homeWidgets – a kezdőlap deklarációja (a főablak építi be).
func (u *mainUI) homeWidgets() Widget {
	return Composite{
		AssignTo: &u.homeView,
		Layout:   VBox{MarginsZero: true},
		Children: []Widget{
			Composite{
				AssignTo: &u.homeStatus,
				Layout:   VBox{MarginsZero: true, SpacingZero: true},
			},
			Label{Text: "Ládáim", Font: Font{Family: "Segoe UI", PointSize: 11, Bold: true}, TextColor: szinHalvany},
			ScrollView{
				AssignTo:        &u.homeList,
				Layout:          VBox{MarginsZero: true, SpacingZero: true},
				HorizontalFixed: true,
			},
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					PushButton{Text: "＋  Másik láda megnyitása…", OnClicked: u.homeOpenOther},
					HSpacer{},
					PushButton{Text: "Haladó nézet  ›", OnClicked: func() { u.setView(false) }},
				},
			},
		},
	}
}

// setView – kezdőlap (true) vagy haladó nézet (false).
func (u *mainUI) setView(home bool) {
	u.homeView.SetVisible(home)
	u.advView.SetVisible(!home)
	st := u.loadSettings()
	if st.Advanced != !home {
		st.Advanced = !home
		u.saveSettings(st)
	}
	if home {
		u.refreshHome()
	}
}

func (u *mainUI) homeItems() []homeItem {
	var items []homeItem
	localNames := map[string]bool{}
	cacheDir := strings.ToLower(filepath.Join(u.dir, "gyorsitotar"))
	for _, p := range u.knownContainers() {
		if strings.HasPrefix(strings.ToLower(p), cacheDir) {
			continue
		}
		if _, err := os.Stat(p); err != nil {
			continue
		}
		dir := filepath.Dir(p)
		sub := "Ezen a gépen: " + dir
		if strings.Contains(strings.ToLower(dir), "onedrive") {
			sub = "OneDrive-mappában (a OneDrive program szinkronizálja): " + dir
		}
		it := homeItem{title: strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)), sub: sub, path: p}
		if u.mnt != nil && u.mnt.cloud == nil && strings.EqualFold(filepath.Clean(u.mnt.path), filepath.Clean(p)) {
			it.mounted = true
		}
		localNames[strings.ToLower(filepath.Base(p))] = true
		items = append(items, it)
	}
	for _, a := range u.loadCloud() {
		mounted := u.mnt != nil && u.mnt.cloud != nil && u.mnt.cloud.a.Key() == a.Key()
		if localNames[strings.ToLower(a.GalName)] && !mounted {
			continue // a tulajdonosnál a OneDrive-mappában lévő példány a jó
		}
		t := a.Label
		if t == "" {
			t = strings.TrimSuffix(a.GalName, ".gal")
		}
		items = append(items, homeItem{title: t, sub: "Felhőben – internet kell hozzá. Kinyitáskor letöltöm, lezáráskor visszatöltöm, és a gépen nem marad nyoma.",
			cloud: a, mounted: mounted})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].mounted && !items[j].mounted })
	return items
}

// refreshHome – a kezdőlap újrarajzolása az aktuális állapotból.
func (u *mainUI) refreshHome() {
	if u.homeView == nil || !u.homeView.Visible() {
		return
	}
	items := u.homeItems()
	st := u.statusCard()
	sig := fmt.Sprint(u.mnt != nil, u.bg != nil, len(items))
	for _, it := range items {
		sig += "|" + it.title + it.sub + fmt.Sprint(it.mounted)
	}
	if sig == u.homeSig && u.homeStatusCard != nil {
		// csak a százalék/állapot változott: elég az állapotkártyát újrarajzolni
		u.homeStatusCard.title, u.homeStatusCard.sub = st.title, st.sub
		u.homeStatusCard.w.Invalidate()
		return
	}
	u.homeSig = sig
	u.homeView.SetSuspended(true)
	defer u.homeView.SetSuspended(false)
	clear := func(c walk.Container) {
		ch := c.Children()
		for i := ch.Len() - 1; i >= 0; i-- {
			ch.At(i).Dispose()
		}
	}
	clear(u.homeStatus)
	clear(u.homeList)

	u.addCard(u.homeStatus, st, 92)
	u.homeStatusCard = st

	if len(items) == 0 {
		u.addCard(u.homeList, &homeCard{icon: "lada", title: "Még nincs ládád",
			sub: "Ha valaki megosztott veled egy ládát, a Haladó nézetben vedd át (Konténer fül). Ha te hozol létre újat: Haladó nézet → Konténer → Új konténer."}, 96)
	}
	for _, it := range items {
		it := it
		c := &homeCard{title: it.title, sub: it.sub, icon: "lada"}
		if it.cloud != nil {
			c.icon = "felho"
		}
		if it.mounted {
			c.accent = szinZold
			c.pills = []*pill{
				{text: "Megnyitás", color: szinKek, do: func() {
					if u.mnt != nil {
						openExplorer(u.mnt.letter)
					}
				}},
				{text: "Lezárás", color: szinNarancs, do: u.homeClose},
			}
		} else {
			col := szinZold
			if u.mnt != nil || (it.cloud != nil && u.bg != nil) {
				col = szinSzurkeGmb
			}
			c.pills = []*pill{{text: "Kinyitás", color: col, do: func() { u.homeOpen(it) }}}
		}
		u.addCard(u.homeList, c, 96)
	}
	VSpacer{}.Create(NewBuilder(u.homeList))
}

func openExplorer(letter string) {
	exec.Command("explorer.exe", letter+`:\`).Start()
}

func (u *mainUI) homeLetter(key string) string {
	letters := freeLetters()
	if len(letters) == 0 {
		return ""
	}
	if l, ok := u.loadSettings().Letters[key]; ok {
		for _, x := range letters {
			if x == l {
				return l
			}
		}
	}
	return letters[len(letters)-1] // a betűsor végéről (Z, Y…), hogy ne ütközzön pendrive-val
}

func (u *mainUI) homeOpen(it homeItem) {
	if u.mnt != nil {
		infoBox(u.mw, "Már nyitva van egy láda ("+u.mnt.letter+":). Előbb zárd le azt.")
		return
	}
	if it.cloud != nil && u.bg != nil {
		infoBox(u.mw, "Még tart az előző láda feltöltése a felhőbe ("+u.bg.label+"). Ha kész, kinyithatod.")
		return
	}
	if demo == nil && bemutato == nil && !winfspInstalled() {
		errBox(u.mw, "A kinyitáshoz telepíteni kell a WinFsp-t (ingyenes):\nhttps://winfsp.dev/rel/\n\n"+
			"Telepítés után indítsd újra a RealPassGAL-t.", nil)
		return
	}
	key := strings.ToLower(it.path)
	if it.cloud != nil {
		key = "felho:" + it.cloud.Key()
	}
	letter := u.homeLetter(key)
	if letter == "" {
		errBox(u.mw, "Nincs szabad meghajtóbetű.", nil)
		return
	}
	if it.cloud != nil {
		u.cloudOpen(it.cloud, letter, false)
	} else {
		u.mountPath(it.path, letter, false, nil)
	}
	if u.mnt != nil {
		openExplorer(u.mnt.letter)
	}
	u.refreshHome()
}

func (u *mainUI) homeClose() {
	if u.unmount() {
		u.refreshHome()
	}
}

func (u *mainUI) homeOpenOther() {
	if u.mnt != nil {
		infoBox(u.mw, "Már nyitva van egy láda ("+u.mnt.letter+":). Előbb zárd le azt.")
		return
	}
	fd := &walk.FileDialog{Title: "Melyik ládát nyitod ki?", Filter: "RealPassGAL láda (*.gal)|*.gal",
		InitialDirPath: filepath.Dir(u.loadSettings().LastPath)}
	if ok, _ := fd.ShowOpen(u.mw); !ok {
		return
	}
	u.homeOpen(homeItem{path: fd.FilePath})
}

// statusCard – mi történik most (feltöltés / nyitva / minden zárva).
func (u *mainUI) statusCard() *homeCard {
	st := &homeCard{}
	switch {
	case u.bg != nil:
		st.icon, st.accent = "feltoltes", szinIndigo
		st.title = fmt.Sprintf("Feltöltés a felhőbe: %d%%", u.bg.pct)
		st.sub = u.bg.label + " – a háttérben megy, közben dolgozhatsz. Amíg nincs kész, ne kapcsold ki a gépet."
	case u.mnt != nil:
		st.icon, st.accent = "nyitva", szinZold
		st.title = "Nyitva: " + u.mnt.letter + ": meghajtó"
		st.sub = "Dolgozhatsz rajta a Fájlkezelőben. Ha végeztél, nyomd meg a „Lezárás” gombot."
		if u.mnt.fs.ReadOnly() {
			st.sub = "Csak olvasható – most más dolgozik rajta, vagy te vitted el."
		}
	default:
		st.icon, st.accent = "zarva", szinHalvany
		st.title = "Minden láda zárva"
		st.sub = "Válaszd ki lent, melyiket nyitod ki."
	}
	return st
}
