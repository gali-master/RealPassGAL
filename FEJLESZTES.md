# RealPassGAL – fejlesztői jegyzet

Ezt a fájlt olvasd el ELŐSZÖR, mielőtt bármihez hozzányúlsz. Rövid, pontos, naprakész.

## Mi ez

Go nyelvű, Windowsos, TrueCrypt-szerű titkosított „láda” (.gal), amit WinFsp-vel
meghajtóként csatolunk fel. Két-négy ember közösen használ egy ládát. A ládát
OneDrive-on (Microsoft 365 üzleti) osztjuk meg. A partner gépén nem kell
Microsoft-fiók: a program alkalmazásként, csak a láda mappájára kapott joggal fér
hozzá (Graph, client credentials).

Titkosítás: X25519 + Ed25519 identitás, 1M×32 B-os kulcskönyv (személyesen,
pendrive-on adjuk át), XChaCha20-Poly1305, Argon2id, HKDF. A/B fejléc a
mentésszám paritásával, copy-on-write blokkok, aláírt fejléc.

## Fájlok

- `core/` – minden logika, UI nélkül, tesztekkel (`go test ./core`).
  - `container.go`, `fs.go`, `rekey.go`, `lock.go`, `localdb.go`, `store.go`
  - `cloud.go` – Graph-kliens (tétlenségi őr: `CloudIdleTimeout`), `.galfelho`
    átadás, gyorsítótár, `PeekGeneration`, `PeekIdentity`
  - `release.go` – aláírt kiadás, frissítés (`ErrUnknownSigner`)
- `ui_home.go` – a kezdőlap (kirajzolt kártyák, `ikonok/*.png` beágyazva)
- `ui_main.go` – főablak, Nézet menü, Haladó nézet (a régi fülek)
- `ui_mount.go`, `ui_cloud.go`, `ui_lada.go`, `ui_container.go`, `ui_login.go`,
  `ui_entropy.go`, `update_windows.go`, `fuse_windows.go`, `help_hu.go`
- `ikonok/` – a kezdőlap képei (a felhasználó ChatGPT-vel készített tervéből
  kivágva). A `g_mappa_alap.png` felirat nélküli: a feliratot a program rajzolja.
- `felho/*.ps1` – a tulajdonos beállító szkriptjei (ASCII + BOM, PS 5.1)
- `alairasok/vX.Y.Z.sig` – a felhasználó aláírásai

## Kiadás

1. `version.go` → új verzió, `VALTOZASOK.txt` tetejére a változások.
2. `go vet` (GOOS=windows), `go test ./core`.
3. Commit **gali-master** névvel (194801725+gali-master@users.noreply.github.com),
   Claude csak társszerző. Push a `main`-re.
4. `gh api -X POST repos/gali-master/RealPassGAL/actions/workflows/kiadas.yml/dispatches -f ref=main -f 'inputs[elozetes]=false'`
   (próbához `true`: azt a frissítő nem látja). GraphQL nem megy, csak REST.
5. A felhasználó aláírja: Súgó → Kiadás aláírása. A `.sig` fájlt csak az ő
   kifejezett engedélyével olvassuk be a gépéről, és tesszük az `alairasok/`-ba
   → az `alairas.yml` csatolja a kiadáshoz.
6. Kiadott verziót/címkét nem törlünk; hiba esetén új verziószám.

Helyi próba-exe (kiadás nélkül), ugyanúgy, mint a CI:
`rsrc -arch amd64 -manifest realpassgal.manifest -o rsrc_windows_amd64.syso`, majd
`GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-H windowsgui -s -w"`,
utána a `.syso`-t törölni.

## Munkaszabályok (a felhasználó kérte, kötelezőek)

- Mindig magyarul.
- Egyszerre EGY lépés, és várj a válaszára.
- A gépén SEMMIT ne csinálj kérdezés nélkül (listázás, olvasás, írás, törlés):
  írd le pontosan, mely fájlokkal mi történik, és várd meg az igent. Egy korábbi
  engedély nem érvényes a következő műveletre.
- Állapotot változtató lépés előtt figyelmeztess. Titkot tartalmazó kimenet előtt szólj.
- A valódi útvonalát, felhasználónevét ne tedd közzé (repó, kiadás, dokumentáció).
- A felhős JSON titkot ne kérd el, ne másold be sehova.
- Egy fájlt egy csatornán adj át (ne párhuzamosan chatben és a gépére is).
- Felhasználói szövegben soha ne írd, hogy valami „egy későbbi verzióban jön” –
  építsd meg.
- Ne találgass: amit nem ellenőriztél (pl. egy könyvtári függvény viselkedését),
  azt mondd ki, vagy ellenőrizd. A Windows-felületet nem tudod futtatni –
  a felhasználó próbálja ki, képernyőképpel jelez.

## Jelenlegi állapot (1.4.1)

- Kezdőlap: csoportok („Felhőben” / „Csak ezen a gépen” / „Régi másolatok”),
  Kinyitás → automatikus betű + Fájlkezelő, Mappa megnyitása, Lezárás,
  háttérfeltöltés százalékkal, kilépéskor megvárja a feltöltést.
- Tulajdonos: a ládát a Microsoft OneDrive programmal szinkronizálja, a helyi
  példányt nyitja (differenciális feltöltés); AirLiveDrive-szerű meghajtó-programot
  NEM használ erre. Partner: felhős hozzáférés (.galfelho), letöltés/visszatöltés.
- A régi fülek a Haladó nézetben változatlanok.

## Következő szakasz (ebben a sorrendben)

1. **Próba üzemmód („fél demo”)**: a felhasználó egyedül, a saját gépén végig
   tudjon menni az első indításon és a kulcsmegosztáson, mintha két ember lenne
   („Én” és egy kitalált „Próba Partner”), a valódi `adatok` mappához nem nyúlva
   (külön, ideiglenes adatmappa; egy „pendrive”-ot egy mappa helyettesíthet).
2. **Pendrive-os átadó csomag** (EGY fájl): nyilvános kulcs + kulcskönyv +
   felhős hozzáférés egyben, lezárva és aláírva. A program magától észleli a
   pendrive-ot, nagy zöld gomb, kiírás után VISSZAOLVASÁS és ellenőrzés
   (kontakthiba!), „Kiveheted ✓” és biztonságos leválasztás. A másik gépen:
   bedug, a program mutatja, mit talált, zöld gomb, „Minden rendben ✓”.
3. **Sorvezető**: számozott buborékok (① ② ③ ④), „Most a 2. lépésnél vagy,
   még 2 lépés a használatig”. Nem varázsló, ami helyette dönt – csak mutatja,
   hol tart.
4. **Barátságos első indulás** a kezdőlap stílusában.
5. **Semmi ne tűnjön el**: törölt kulcskönyv/beállítás → „Törölt elemek”,
   visszaállítható; minden mentés után „hová került” + „Megmutatom”.
6. Gombnevek: „Felhős hozzáférés átvétele” → beolvadjon az átadó csomagba.
