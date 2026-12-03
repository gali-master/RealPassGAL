//go:build windows

package main

// Kezdőlap: a napi használathoz csak ennyi kell – a ládák listája egy-egy nagy
// „Kinyitás” gombbal, és egy állapotkártya, ami mindig megmondja, mi történik.
// Minden más (kulcsok, kulcskönyvek, beállítások) a Haladó nézetben van.
// A helyi és a felhős ládák külön csoportban, külön jelöléssel látszanak.

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"github.com/lxn/win"

	"realpassgal/core"
)

//go:embed ikonok/*.png
var ikonFS embed.FS

var (
	ikonForras = map[string]image.Image{}
	ikonCache  = map[string]*walk.Bitmap{}
)

func ikonKep(name string) image.Image {
	if im, ok := ikonForras[name]; ok {
		return im
	}
	raw, err := ikonFS.ReadFile("ikonok/" + name + ".png")
	if err != nil {
		return nil
	}
	im, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	ikonForras[name] = im
	return im
}

// ikonMeret – a kép pontosan w×h képpontra kicsinyítve (dobozszűrő, élsimítva).
func ikonMeret(name string, w, h int) *walk.Bitmap {
	key := fmt.Sprintf("%s/%d/%d", name, w, h)
	if b, ok := ikonCache[key]; ok {
		return b
	}
	src := ikonKep(name)
	if src == nil || w <= 0 || h <= 0 {
		return nil
	}
	b, err := walk.NewBitmapFromImageForDPI(kicsinyit(src, w, h), 96)
	if err != nil {
		return nil
	}
	// méretezéskor ne gyűljenek a régi méretek: névenként csak a legutóbbi marad
	for k, old := range ikonCache {
		if strings.HasPrefix(k, name+"/") && name == "fejlec" {
			old.Dispose()
			delete(ikonCache, k)
		}
	}
	ikonCache[key] = b
	return b
}

func kicsinyit(src image.Image, w, h int) *image.NRGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0 := sb.Min.Y + y*sh/h
		y1 := sb.Min.Y + (y+1)*sh/h
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < w; x++ {
			x0 := sb.Min.X + x*sw/w
			x1 := sb.Min.X + (x+1)*sw/w
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, a, n uint64
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					cr, cg, cb, ca := src.At(xx, yy).RGBA() // előszorzott
					r, g, bl, a, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca), n+1
				}
			}
			if a == 0 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(r * 255 / a), G: uint8(g * 255 / a), B: uint8(bl * 255 / a), A: uint8(a / n >> 8),
			})
		}
	}
	return dst
}

// Színek – a terv alapján
var (
	szinHatter    = walk.RGB(242, 245, 252)
	szinKartya    = walk.RGB(255, 255, 255)
	szinKeret     = walk.RGB(222, 229, 240)
	szinNyitottH  = walk.RGB(227, 241, 254)
	szinNyitottK  = walk.RGB(102, 189, 254)
	szinCim       = walk.RGB(15, 23, 42)
	szinHalvany   = walk.RGB(71, 85, 105)
	szinKek       = walk.RGB(17, 117, 253)
	szinFelho     = walk.RGB(14, 165, 233)
	szinGep       = walk.RGB(100, 116, 139)
	szinNarancs   = walk.RGB(249, 115, 22)
	szinSav       = walk.RGB(226, 232, 240)
	szinZoldH     = walk.RGB(232, 249, 240)
	szinZoldK     = walk.RGB(167, 227, 190)
	szinKekH      = walk.RGB(225, 241, 253)
	szinKekK      = walk.RGB(140, 209, 253)
	szinNarancsH  = walk.RGB(254, 243, 233)
	szinNarancsK  = walk.RGB(252, 210, 160)
	szinFigyelmez = walk.RGB(180, 83, 9)
)

const (
	homeFelho = iota
	homeOneDrive
	homeHelyi
	homeRegi
)

type homeItem struct {
	kind       int
	title, sub string
	path       string            // helyi láda
	cloud      *core.CloudAccess // felhős láda
	mounted    bool
}

// gomb – kép-gomb a kártyán
type gomb struct {
	kep  string
	text string         // ha nem üres: a képre rajzolt felirat (a kép felirat nélküli alap)
	rect walk.Rectangle // képpontban, a rajzoláskor számolva
	do   func()
}

type jelveny struct {
	text string
	bg   walk.Color
	fg   walk.Color
}

const (
	kartyaLada = iota
	kartyaAllapot
	kartyaCimsor
	kartyaFejlec
)

// homeCard – egy kirajzolt elem a kezdőlapon (fejléc, állapot, csoportcím, láda).
type homeCard struct {
	u        *mainUI
	w        *walk.CustomWidget
	kind     int
	icon     string
	title    string
	sub      string
	subColor walk.Color
	bg, brd  walk.Color
	badges   []jelveny
	gombok   []*gomb
	progress int    // 0..100, -1 = nincs
	cardDo   func() // kattintás a kártyára (gombon kívül)
}

var fontCim, fontAl, fontJel, fontCsoport, fontAllapot, fontGomb *walk.Font

func homeFonts() {
	if fontCim != nil {
		return
	}
	fontCim, _ = walk.NewFont("Segoe UI", 14, walk.FontBold)
	fontAl, _ = walk.NewFont("Segoe UI", 10, 0)
	fontJel, _ = walk.NewFont("Segoe UI", 9, walk.FontBold)
	fontCsoport, _ = walk.NewFont("Segoe UI", 13, walk.FontBold)
	fontAllapot, _ = walk.NewFont("Segoe UI", 13, walk.FontBold)
	fontGomb, _ = walk.NewFont("Segoe UI", 12, walk.FontBold)
}

var (
	szelessegCache = map[string]int{}
	merofontok     = map[string]win.HFONT{}
)

// szoveg – a szöveg tényleges szélessége képpontban, közvetlenül a GDI-vel mérve
// (ugyanazzal a betűvel, amivel a walk rajzol: Segoe UI, adott pontméret, DPI).
func szoveg(cv *walk.Canvas, text string, pt int, bold bool) int {
	dpi := cv.DPI()
	key := fmt.Sprintf("%d/%v/%d/%s", pt, bold, dpi, text)
	if w, ok := szelessegCache[key]; ok {
		return w
	}
	fk := fmt.Sprintf("%d/%v/%d", pt, bold, dpi)
	hf, ok := merofontok[fk]
	if !ok {
		var lf win.LOGFONT
		lf.LfHeight = -int32(win.MulDiv(int32(pt), int32(dpi), 72))
		lf.LfWeight = win.FW_NORMAL
		if bold {
			lf.LfWeight = win.FW_BOLD
		}
		lf.LfCharSet = win.DEFAULT_CHARSET
		lf.LfQuality = win.CLEARTYPE_QUALITY
		face, _ := syscall.UTF16FromString("Segoe UI")
		copy(lf.LfFaceName[:], face)
		hf = win.CreateFontIndirect(&lf)
		merofontok[fk] = hf
	}
	hdc := cv.HDC()
	old := win.SelectObject(hdc, win.HGDIOBJ(hf))
	defer win.SelectObject(hdc, old)
	u16, _ := syscall.UTF16FromString(text)
	var sz win.SIZE
	w := len([]rune(text)) * dpi / 12 // tartalék becslés
	if len(u16) > 1 && win.GetTextExtentPoint32(hdc, &u16[0], int32(len(u16)-1), &sz) {
		w = int(sz.CX)
	}
	szelessegCache[key] = w
	return w
}

func brush(c walk.Color) *walk.SolidColorBrush {
	b, _ := walk.NewSolidColorBrush(c)
	return b
}

func fill(cv *walk.Canvas, c walk.Color, r walk.Rectangle, rad int) {
	b := brush(c)
	if rad > 0 {
		cv.FillRoundedRectanglePixels(b, r, walk.Size{Width: rad, Height: rad})
	} else {
		cv.FillRectanglePixels(b, r)
	}
	b.Dispose()
}

// kepIde – a kép arányosan, a téglalapba illesztve, középre.
func kepIde(cv *walk.Canvas, name string, r walk.Rectangle) walk.Rectangle {
	src := ikonKep(name)
	if src == nil {
		return walk.Rectangle{}
	}
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	w, h := r.Width, r.Width*sh/sw
	if h > r.Height {
		h, w = r.Height, r.Height*sw/sh
	}
	dst := walk.Rectangle{X: r.X + (r.Width-w)/2, Y: r.Y + (r.Height-h)/2, Width: w, Height: h}
	if bm := ikonMeret(name, w, h); bm != nil {
		cv.DrawImagePixels(bm, walk.Point{X: dst.X, Y: dst.Y})
	}
	return dst
}

func (c *homeCard) paint(cv *walk.Canvas, _ walk.Rectangle) error {
	homeFonts()
	b := c.w.ClientBoundsPixels()
	s := float64(c.w.DPI()) / 96
	p := func(v int) int { return int(float64(v)*s + 0.5) }
	fill(cv, szinHatter, b, 0)

	switch c.kind {
	case kartyaFejlec:
		// a fejléckép kitölti a szélességet, a fölösleget alul-felül levágjuk
		src := ikonKep("fejlec")
		if src == nil {
			return nil
		}
		sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
		h := b.Width * sh / sw
		if bm := ikonMeret("fejlec", b.Width, h); bm != nil {
			cv.DrawImagePixels(bm, walk.Point{X: 0, Y: (b.Height - h) / 2})
		}
		return nil
	case kartyaCimsor:
		x := p(4)
		if c.icon != "" {
			kepIde(cv, c.icon, walk.Rectangle{X: x, Y: p(6), Width: p(30), Height: b.Height - p(10)})
			x += p(38)
		}
		cv.DrawTextPixels(c.title, fontCsoport, szinCim, walk.Rectangle{X: x, Y: p(4), Width: b.Width - x, Height: b.Height - p(6)},
			walk.TextVCenter|walk.TextSingleLine)
		if c.sub != "" {
			tw := szoveg(cv, c.title, 13, true)
			cv.DrawTextPixels(c.sub, fontAl, c.subColor, walk.Rectangle{X: x + tw + p(14), Y: p(4), Width: b.Width - x - tw - p(18), Height: b.Height - p(6)},
				walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
		}
		return nil
	}

	card := walk.Rectangle{X: p(2), Y: p(4), Width: b.Width - p(4), Height: b.Height - p(8)}
	fill(cv, c.brd, card, p(18))
	in := walk.Rectangle{X: card.X + p(1), Y: card.Y + p(1), Width: card.Width - p(2), Height: card.Height - p(2)}
	if c.brd == szinNyitottK {
		in = walk.Rectangle{X: card.X + p(2), Y: card.Y + p(2), Width: card.Width - p(4), Height: card.Height - p(4)}
	}
	fill(cv, c.bg, in, p(16))

	x := in.X + p(14)
	iconW := p(84)
	if c.kind == kartyaAllapot {
		iconW = p(64)
	}
	if c.icon != "" {
		kepIde(cv, c.icon, walk.Rectangle{X: x, Y: in.Y + p(8), Width: iconW, Height: in.Height - p(16)})
		x += iconW + p(16)
	}

	// gombok jobbról balra
	right := in.X + in.Width - p(16)
	gh := p(42)
	for i := len(c.gombok) - 1; i >= 0; i-- {
		g := c.gombok[i]
		src := ikonKep(g.kep)
		if src == nil {
			continue
		}
		gw := gh * src.Bounds().Dx() / src.Bounds().Dy()
		g.rect = walk.Rectangle{X: right - gw, Y: in.Y + (in.Height-gh)/2, Width: gw, Height: gh}
		kepIde(cv, g.kep, g.rect)
		if g.text != "" {
			// a felirat a mappa-ikon utáni részen, középre (az alapkép 22%-ától a 96%-áig)
			tr := walk.Rectangle{X: g.rect.X + g.rect.Width*22/100, Y: g.rect.Y, Width: g.rect.Width * 74 / 100, Height: g.rect.Height}
			cv.DrawTextPixels(g.text, fontGomb, walk.RGB(255, 255, 255), tr, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
		}
		right -= gw + p(12)
	}
	textW := right - x - p(6)
	if textW < p(60) {
		textW = p(60)
	}
	y := in.Y + p(12)
	font := fontCim
	if c.kind == kartyaAllapot {
		font = fontAllapot
	}
	cv.DrawTextPixels(c.title, font, szinCim, walk.Rectangle{X: x, Y: y, Width: textW, Height: p(28)},
		walk.TextSingleLine|walk.TextEndEllipsis)
	y += p(30)
	if c.progress >= 0 {
		bar := walk.Rectangle{X: x, Y: y + p(2), Width: textW, Height: p(10)}
		fill(cv, szinSav, bar, p(10))
		if c.progress > 0 {
			fill(cv, szinNarancs, walk.Rectangle{X: bar.X, Y: bar.Y, Width: bar.Width * c.progress / 100, Height: bar.Height}, p(10))
		}
		y += p(18)
	}
	if c.sub != "" {
		sc := c.subColor
		if sc == 0 {
			sc = szinHalvany
		}
		subH := in.Y + in.Height - y - p(8)
		if len(c.badges) > 0 {
			subH = p(20)
		}
		cv.DrawTextPixels(c.sub, fontAl, sc, walk.Rectangle{X: x, Y: y, Width: textW, Height: subH},
			walk.TextWordbreak|walk.TextEndEllipsis)
		y += subH + p(4)
	}
	// jelvények: diszkrét jelölés – színes pötty és színes kis felirat, háttér nélkül
	// (hogy ne lehessen gombnak nézni)
	bx := x
	for _, j := range c.badges {
		col := j.bg
		if col == walk.RGB(255, 255, 255) {
			col = j.fg
		}
		dot := p(8)
		fill(cv, col, walk.Rectangle{X: bx, Y: y + (p(20)-dot)/2, Width: dot, Height: dot}, dot)
		bx += dot + p(6)
		tw := szoveg(cv, j.text, 9, true)
		cv.DrawTextPixels(j.text, fontJel, col, walk.Rectangle{X: bx, Y: y, Width: tw + p(2), Height: p(20)},
			walk.TextVCenter|walk.TextSingleLine)
		bx += tw + p(18)
	}
	return nil
}

func (c *homeCard) hit(x, y int) *gomb {
	for _, g := range c.gombok {
		if x >= g.rect.X && x < g.rect.X+g.rect.Width && y >= g.rect.Y && y < g.rect.Y+g.rect.Height {
			return g
		}
	}
	return nil
}

func (c *homeCard) click(x, y int, btn walk.MouseButton) {
	if btn != walk.LeftButton {
		return
	}
	g := c.hit(x, y)
	if g == nil && c.cardDo != nil {
		c.u.mw.Synchronize(c.cardDo)
		return
	}
	if g != nil && g.do != nil {
		// később, az egéresemény után: a művelet újraépítheti a kártyákat (ezt is)
		c.u.mw.Synchronize(g.do)
	}
}

func (c *homeCard) move(x, y int, _ walk.MouseButton) {
	if g := c.hit(x, y); (g != nil && g.do != nil) || (g == nil && c.cardDo != nil) {
		c.w.SetCursor(walk.CursorHand())
	} else {
		c.w.SetCursor(walk.CursorArrow())
	}
}

func (u *mainUI) addCard(parent walk.Container, c *homeCard, height int) {
	c.u = u
	if c.bg == 0 {
		c.bg = szinKartya
	}
	if c.brd == 0 {
		c.brd = szinKeret
	}
	CustomWidget{
		AssignTo:            &c.w,
		MinSize:             Size{Width: 300, Height: height},
		MaxSize:             Size{Height: height},
		InvalidatesOnResize: true,
		DoubleBuffering:     true,
		PaintPixels:         c.paint,
		OnMouseUp:           c.click,
		OnMouseMove:         c.move,
	}.Create(NewBuilder(parent))
}

// homeWidgets – a kezdőlap deklarációja (a főablak építi be).
func (u *mainUI) homeWidgets() Widget {
	fej := &homeCard{kind: kartyaFejlec}
	fej.u = u
	return Composite{
		AssignTo:   &u.homeView,
		Background: SolidColorBrush{Color: szinHatter},
		Layout:     VBox{MarginsZero: true},
		Children: []Widget{
			CustomWidget{
				AssignTo:            &fej.w,
				MinSize:             Size{Width: 300, Height: 96},
				MaxSize:             Size{Height: 96},
				InvalidatesOnResize: true,
				DoubleBuffering:     true,
				PaintPixels:         fej.paint,
			},
			Composite{
				Layout: VBox{Margins: Margins{Left: 12, Right: 12}},
				Children: []Widget{
					Label{Text: "Szia, " + u.me.Name + "!", Font: Font{Family: "Segoe UI", PointSize: 18, Bold: true}, TextColor: szinCim},
					Composite{
						AssignTo: &u.homeStatus,
						MinSize:  Size{Height: 100},
						MaxSize:  Size{Height: 100},
						Layout:   VBox{MarginsZero: true, SpacingZero: true},
					},
					Composite{
						AssignTo: &u.homeList,
						Layout:   VBox{MarginsZero: true, SpacingZero: true},
					},
				},
			},
			VSpacer{},
			Composite{
				Layout: HBox{Margins: Margins{Left: 12, Right: 12, Bottom: 8}},
				Children: []Widget{
					PushButton{Text: "＋  Másik láda megnyitása…", MinSize: Size{Height: 34}, Font: Font{Family: "Segoe UI", PointSize: 11}, OnClicked: u.homeOpenOther},
					HSpacer{},
					LinkLabel{Text: `<a id="halado">Haladó nézet  ›</a>`, Font: Font{Family: "Segoe UI", PointSize: 12, Bold: true},
						OnLinkActivated: func(*walk.LinkLabelLink) { u.setView(false) }},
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
		u.homeSig = ""
		u.refreshHome()
	}
}

// homeItems – a ládák három csoportban:
//
//	felhő: a közös példány (felhős hozzáférés, vagy a OneDrive program által szinkronizált mappa),
//	helyi: csak ezen a gépen létező láda,
//	régi:  ugyanannak a ládának egy régebbi másolata – ezt nem szabad összekeverni az élővel.
func (u *mainUI) homeItems() (felho, helyi, regi []homeItem) {
	type loc struct {
		it       homeItem
		uuid     [16]byte
		gen      uint64
		ok       bool
		onedrive bool
	}
	var locs []*loc
	cacheDir := strings.ToLower(filepath.Join(u.dir, "gyorsitotar"))
	for _, p := range u.knownContainers() {
		if strings.HasPrefix(strings.ToLower(p), cacheDir) {
			continue
		}
		if _, err := os.Stat(p); err != nil {
			continue
		}
		l := &loc{it: homeItem{title: strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)), path: p}}
		l.uuid, l.gen, l.ok = core.PeekIdentity(p)
		l.onedrive = strings.Contains(strings.ToLower(filepath.Dir(p)), "onedrive")
		if u.mnt != nil && u.mnt.cloud == nil && strings.EqualFold(filepath.Clean(u.mnt.path), filepath.Clean(p)) {
			l.it.mounted = true
		}
		locs = append(locs, l)
	}
	where := func(l *loc) string {
		if l.onedrive {
			return "a OneDrive-mappádban"
		}
		return filepath.Dir(l.it.path)
	}
	// ugyanannak a ládának a példányai: a legfrissebb (egyenlőnél a OneDrive-os) az élő
	best := map[[16]byte]*loc{}
	for _, l := range locs {
		if !l.ok {
			continue
		}
		b := best[l.uuid]
		if b == nil || l.gen > b.gen || (l.gen == b.gen && l.onedrive && !b.onedrive) {
			best[l.uuid] = l
		}
	}
	cloudNames := map[string]bool{}
	clouds := u.loadCloud()
	for _, a := range clouds {
		cloudNames[strings.ToLower(a.GalName)] = true
	}
	oneDriveNames := map[string]bool{}
	for _, l := range locs {
		it := l.it
		if b := best[l.uuid]; l.ok && b != l && !it.mounted {
			it.kind = homeRegi
			it.sub = "Van frissebb példánya (" + where(b) + ") – ebbe ne dolgozz."
			regi = append(regi, it)
			continue
		}
		name := strings.ToLower(filepath.Base(l.it.path))
		switch {
		case l.onedrive:
			oneDriveNames[name] = true
			it.kind = homeOneDrive
			it.sub = "Ez a közös példány – a OneDrive program viszi fel a változásokat."
			felho = append(felho, it)
		case cloudNames[name] && !it.mounted:
			it.kind = homeRegi
			it.sub = "A felhőben lévő a közös példány – ebbe ne dolgozz."
			regi = append(regi, it)
		default:
			it.kind = homeHelyi
			it.sub = "Mappa: " + where(l)
			helyi = append(helyi, it)
		}
	}
	for _, a := range clouds {
		mounted := u.mnt != nil && u.mnt.cloud != nil && u.mnt.cloud.a.Key() == a.Key()
		if oneDriveNames[strings.ToLower(a.GalName)] && !mounted {
			continue // a tulajdonosnál a OneDrive-mappában lévő példány ugyanez
		}
		t := a.Label
		if t == "" {
			t = strings.TrimSuffix(a.GalName, ".gal")
		}
		felho = append(felho, homeItem{title: t, cloud: a, mounted: mounted, kind: homeFelho,
			sub: "Internet kell hozzá. Lezárás után megvárja a feltöltést."})
	}
	return
}

// statusCard – mi történik most (feltöltés / nyitva / minden zárva).
func (u *mainUI) statusCard() *homeCard {
	st := &homeCard{kind: kartyaAllapot, progress: -1}
	switch {
	case u.bg != nil:
		st.icon, st.bg, st.brd = "st_feltolt", szinNarancsH, szinNarancsK
		st.title = fmt.Sprintf("Feltöltés a felhőbe: %d%%", u.bg.pct)
		st.progress = u.bg.pct
		st.sub = u.bg.label + " – a háttérben megy, közben dolgozhatsz. Amíg nincs kész, ne kapcsold ki a gépet."
	case u.mnt != nil:
		st.icon, st.bg, st.brd = "st_nyitva", szinKekH, szinKekK
		st.title = "Nyitva: " + u.mnt.letter + ": meghajtó"
		st.sub = "Dolgozhatsz rajta a Fájlkezelőben. Ha végeztél, nyomd meg a „Lezárás” gombot."
		if u.mnt.cloud != nil {
			st.sub = "Felhős láda – ha végeztél, „Lezárás”: a változásokat visszatöltöm a felhőbe."
		}
		if u.mnt.fs.ReadOnly() {
			st.sub = "Csak olvasható – most más dolgozik rajta, vagy te vitted el."
		}
	default:
		st.icon, st.bg, st.brd = "st_zarva", szinZoldH, szinZoldK
		st.title = "Minden láda zárva"
		st.sub = "A fájljaid biztonságban vannak."
	}
	return st
}

// refreshHome – a kezdőlap újrarajzolása az aktuális állapotból.
func (u *mainUI) refreshHome() {
	if u.homeView == nil || !u.homeView.Visible() {
		return
	}
	felho, helyi, regi := u.homeItems()
	st := u.statusCard()
	sig := fmt.Sprint(u.mnt != nil, u.bg != nil, len(helyi), len(felho), len(regi))
	for _, it := range append(append(append([]homeItem{}, felho...), helyi...), regi...) {
		sig += "|" + it.title + it.sub + fmt.Sprint(it.mounted)
	}
	if sig == u.homeSig && u.homeStatusCard != nil {
		// csak a százalék változott: elég az állapotkártyát újrarajzolni
		u.homeStatusCard.title, u.homeStatusCard.sub, u.homeStatusCard.progress = st.title, st.sub, st.progress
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

	u.addCard(u.homeStatus, st, 100)
	u.homeStatusCard = st

	const cardH, headH = 104, 40
	total := 0
	busy := u.mnt != nil
	add := func(it homeItem) {
		c := &homeCard{kind: kartyaLada, title: it.title, sub: it.sub, icon: "lada_zart", progress: -1}
		white := walk.RGB(255, 255, 255)
		switch it.kind {
		case homeFelho:
			c.icon = "felho_lada"
			c.badges = []jelveny{{"FELHŐBEN", szinFelho, white}}
		case homeOneDrive:
			c.icon = "felho_lada"
			c.badges = []jelveny{{"FELHŐBEN", szinFelho, white}, {"OneDrive program", white, szinFelho}}
		case homeHelyi:
			c.badges = []jelveny{{"CSAK EZEN A GÉPEN", szinGep, white}}
		case homeRegi:
			c.badges = []jelveny{{"RÉGI MÁSOLAT", szinNarancs, white}}
			c.subColor = szinFigyelmez
		}
		if it.mounted {
			c.icon, c.bg, c.brd = "lada_nyitott", szinNyitottH, szinNyitottK
			c.badges = append([]jelveny{{"Nyitva", szinKek, white},
				{u.mnt.letter + ": meghajtó", white, szinKek}}, c.badges...)
			mappa := func() {
				if u.mnt != nil {
					openExplorer(u.mnt.letter)
				}
			}
			c.cardDo = mappa // a nyitott láda kártyájára kattintva is előjön a mappa
			c.gombok = []*gomb{
				{kep: "g_mappa_alap", text: "Mappa megnyitása", do: mappa},
				{kep: "g_lezar", do: u.homeClose},
			}
		} else if busy || it.kind == homeRegi || (it.cloud != nil && u.bg != nil) {
			c.gombok = []*gomb{{kep: "g_kinyit_szurke", do: func() { u.homeOpen(it) }}}
		} else {
			c.gombok = []*gomb{{kep: "g_kinyit", do: func() { u.homeOpen(it) }}}
		}
		u.addCard(u.homeList, c, cardH)
		total += cardH
	}
	group := func(icon, title, sub string, col walk.Color, items []homeItem) {
		if len(items) == 0 {
			return
		}
		u.addCard(u.homeList, &homeCard{kind: kartyaCimsor, icon: icon, title: title, sub: sub, subColor: col}, headH)
		total += headH
		for _, it := range items {
			add(it)
		}
	}
	group("felho_lada", "Felhőben", "a közös példány – ezen dolgoztok mindketten", szinHalvany, felho)
	group("lada_zart", "Csak ezen a gépen", "ezek nem jutnak el a partneredhez", szinHalvany, helyi)
	group("lada_zart", "Régi másolatok", "ezeket ne nyisd ki – van frissebb példányuk", szinFigyelmez, regi)
	if len(helyi)+len(felho)+len(regi) == 0 {
		u.addCard(u.homeList, &homeCard{kind: kartyaLada, icon: "lada_zart", title: "Még nincs ládád", progress: -1,
			sub: "Ha valaki megosztott veled egy ládát: Haladó nézet → Konténer fül → „Felhős hozzáférés átvétele…”. Új ládát ugyanott, az „Új konténer…” gombbal hozhatsz létre."}, cardH)
		total += cardH
	}
	u.homeList.SetMinMaxSize(walk.Size{Height: total}, walk.Size{Height: total})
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
	if it.kind == homeRegi {
		if walk.MsgBox(u.mw, appTitle, "Ez egy RÉGI MÁSOLAT: "+it.sub+"\n\nHa ebbe dolgozol, a partnered nem látja a változásaidat, "+
			"és a közös példányba sem kerülnek át.\n\nBiztosan ezt nyitod ki?",
			walk.MsgBoxYesNo|walk.MsgBoxIconWarning|walk.MsgBoxDefButton2) != walk.DlgCmdYes {
			return
		}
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
	u.homeOpen(homeItem{kind: homeHelyi, path: fd.FilePath})
}
