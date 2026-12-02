# RealPassGAL - 4. lepes: proba BEJELENTKEZES NELKUL, csak az alkalmazas titkos kulcsaval
# Ugyanugy, ahogy Gabi programja fogja csinalni. Semmit nem ir ki titkosat.
# Valtozas a OneDrive-on: letrehoz, majd azonnal torol egy kis probafajlt a lada mappajaban.
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Net.Http

$cfg = Get-Content (Join-Path ([Environment]::GetFolderPath('UserProfile')) "Downloads\realpassgal_alkalmazas.json") -Raw | ConvertFrom-Json
function Ok($t)   { Write-Host ("  [OK]    " + $t) -ForegroundColor Green }
function Hiba($t) { Write-Host ("  [HIBA]  " + $t) -ForegroundColor Red }

# 1) token az alkalmazasnak (nincs felhasznaloi bejelentkezes)
try {
    $tok = Invoke-RestMethod -Method POST -Uri "https://login.microsoftonline.com/$($cfg.tenant)/oauth2/v2.0/token" -Body @{
        client_id = $cfg.appId; client_secret = $cfg.secret
        scope = "https://graph.microsoft.com/.default"; grant_type = "client_credentials" }
    $H = @{ Authorization = "Bearer " + $tok.access_token }
    Ok "1. Az alkalmazas bejelentkezes nelkul azonositotta magat"
} catch { Hiba ("1. Token: " + $_.Exception.Message); Read-Host "ENTER"; exit }

$base = "https://graph.microsoft.com/v1.0/drives/$($cfg.driveId)/items"

# 2) a lada mappajanak listazasa
try {
    $kids = Invoke-RestMethod -Headers $H -Uri "$base/$($cfg.folderId)/children?`$select=id,name,size,@microsoft.graph.downloadUrl"
    $gal = $kids.value | Where-Object { $_.name -ieq $cfg.galName } | Select-Object -First 1
    if ($gal) { Ok ("2. Latja a mappat es a ladat (" + [math]::Round($gal.size/1MB,1) + " MB)") } else { Hiba "2. A mappat latja, de a ladat nem" }
} catch { Hiba ("2. Mappa: " + $_.Exception.Message) }

# 3) a lada elejenek olvasasa darabonkent (csak 12 bajt)
if ($gal) { try {
    $it  = Invoke-RestMethod -Headers $H -Uri "$base/$($gal.id)"
    $url = $it.'@microsoft.graph.downloadUrl'
    if (-not $url) { throw "nem kaptam letoltesi cimet" }
    $c = [System.Net.Http.HttpClient]::new()
    $req = [System.Net.Http.HttpRequestMessage]::new('GET', $url)
    $req.Headers.Range = [System.Net.Http.Headers.RangeHeaderValue]::new(0, 65535)
    $resp = $c.SendAsync($req, [System.Net.Http.HttpCompletionOption]::ResponseHeadersRead).Result
    $st = $resp.Content.ReadAsStreamAsync().Result; $b = New-Object byte[] 12; $n = $st.Read($b, 0, 12)
    $hdr = [Text.Encoding]::ASCII.GetString($b, 0, [Math]::Min($n, 11))
    if ([int]$resp.StatusCode -eq 206 -and $hdr -eq "REALPASSGAL") { Ok "3. Darabonkent olvassa a ladat (fejlec: REALPASSGAL)" }
    else { Hiba ("3. Olvasas: allapot " + [int]$resp.StatusCode + ", fejlec: " + $hdr) }
    $resp.Dispose(); $c.Dispose()
} catch { Hiba ("3. Olvasas: " + $_.Exception.Message) } }

# 4) iras: probafajl letrehozasa a mappaban, majd torlese (igy mukodik majd a .lock is)
try {
    $f = Invoke-RestMethod -Method PUT -Headers $H -ContentType "text/plain" -Body "RealPassGAL proba" -Uri "$base/$($cfg.folderId):/realpassgal_proba.txt:/content"
    Invoke-RestMethod -Method DELETE -Headers $H -Uri "$base/$($f.id)" | Out-Null
    Ok "4. Irni es torolni is tud a mappaban (probafajl letrehozva es torolve)"
} catch { Hiba ("4. Iras: " + $_.Exception.Message) }

# 5) ellenproba: mit lat a OneDrive tobbi reszebol? (neveket nem ir ki, csak darabszamot)
try {
    $fld  = Invoke-RestMethod -Headers $H -Uri "$base/$($cfg.folderId)"
    $p    = ""
    if ($fld.parentReference.path) { $p = ($fld.parentReference.path -replace '^.*?root:?','') }
    $top  = (($p.Trim('/') + "/" + $fld.name).Trim('/') -split '/')[0]
    $root = Invoke-RestMethod -Headers $H -Uri "https://graph.microsoft.com/v1.0/drives/$($cfg.driveId)/root/children?`$select=id,name,folder"
    $all  = @($root.value)
    $ut   = @($all | Where-Object { $_.name -eq $top })
    $mas  = @($all | Where-Object { $_.name -ne $top })
    Write-Host ("  [INFO]  5. A gyokerben latott elemek: " + $all.Count + " (ebbol a ladahoz vezeto mappa: " + $ut.Count + ", MAS: " + $mas.Count + ")")
    if ($mas.Count -eq 0) {
        Ok "5. A gyokerben csak a ladahoz vezeto mappat latja - a OneDrive tobbi resze rejtve"
    } else {
        # van mas is: meg tudja-e nyitni? (az elso mas mappat/fajlt probalja, nevet nem ir ki)
        $x = $mas[0]
        try {
            if ($x.folder) { Invoke-RestMethod -Headers $H -Uri "https://graph.microsoft.com/v1.0/drives/$($cfg.driveId)/items/$($x.id)/children?`$top=1" | Out-Null }
            else           { Invoke-RestMethod -Headers $H -Uri "https://graph.microsoft.com/v1.0/drives/$($cfg.driveId)/items/$($x.id)" | Out-Null }
            Hiba "5. MAS mappat/fajlt is LAT es MEG IS NYIT - a hozzaferes NEM korlatozott!"
        } catch {
            Write-Host "  [INFO]  5. Mas elemek neve latszik, de megnyitni NEM tudja oket" -ForegroundColor Yellow
        }
    }
} catch { Ok ("5. A OneDrive gyokeret nem latja (" + $_.Exception.Message.Split([Environment]::NewLine)[0] + ")") }

Write-Host ""
Read-Host "Kesz. ENTER a bezarashoz"
