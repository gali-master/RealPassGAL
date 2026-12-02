# RealPassGAL - 3. lepes: az alkalmazas jogot kap ANNAK a mappanak, amelyikben a lada van
# A ladat a program maga keresi meg a OneDrive-on. Csak azt az egy mappat erinti.
$ErrorActionPreference = 'Stop'

$cfgPath = Join-Path ([Environment]::GetFolderPath('UserProfile')) "Downloads\realpassgal_alkalmazas.json"
$cfg = Get-Content $cfgPath -Raw | ConvertFrom-Json

$name = (Read-Host "A lada fajlneve (ENTER = titkos_Gabi.gal)").Trim()
if (-not $name) { $name = "titkos_Gabi.gal" }

Write-Host "Bejelentkezes (a bongeszoben, ugyanazzal a ceges ADMIN fiokkal)..."
Connect-MgGraph -Scopes "Sites.FullControl.All","Files.ReadWrite.All" -NoWelcome

$drive = Invoke-MgGraphRequest -Method GET -Uri "/v1.0/me/drive"
$q     = $name.Replace("'","''")
$found = @((Invoke-MgGraphRequest -Method GET -Uri "/v1.0/me/drive/root/search(q='$q')?`$select=name,parentReference,file").value |
           Where-Object { $_.file -and $_.name -ieq $name })

if ($found.Count -eq 0) { Disconnect-MgGraph | Out-Null; throw "Nem talalom a OneDrive-odon: $name" }
if ($found.Count -gt 1) {
    Write-Host "Tobb ilyen nevu fajl van:"
    $found | ForEach-Object { Write-Host ("  " + $_.parentReference.path) }
    Disconnect-MgGraph | Out-Null
    throw "Nevezd at, hogy csak egy legyen, es futtasd ujra."
}

$parentId = $found[0].parentReference.id
if (-not $parentId) { Disconnect-MgGraph | Out-Null; throw "A lada mappaja nem allapithato meg." }
# a keresesi talalatban sokszor nincs utvonal: a mappat kulon lekerdezzuk
$parent = Invoke-MgGraphRequest -Method GET -Uri "/v1.0/drives/$($drive.id)/items/${parentId}?`$select=id,name,root,parentReference"
$isRoot = [bool]$parent.root
$ppath  = ""
if ($parent.parentReference -and $parent.parentReference.path) { $ppath = ($parent.parentReference.path -replace '^/drive/root:?','') }
$path = if ($isRoot) { "/" } else { ($ppath.TrimEnd('/') + "/" + $parent.name) }
if ($isRoot) {
    Disconnect-MgGraph | Out-Null
    throw "A lada a OneDrive GYOKEREBEN van. Tedd egy kulon mappaba (pl. Titkos_Gabi), es futtasd ujra."
}

$kids = Invoke-MgGraphRequest -Method GET -Uri "/v1.0/drives/$($drive.id)/items/$parentId/children?`$select=name"
$gal  = @($kids.value | Where-Object { $_.name -like '*.gal' })
Write-Host ""
Write-Host ("Megtalaltam. Mappa: " + $path)
Write-Host ("A mappaban " + $gal.Count + " db .gal van: " + (($gal | ForEach-Object { $_.name }) -join ", "))
$ok = Read-Host "Erre a mappara kapjon irasi/olvasasi jogot az alkalmazas? (i/n)"
if ($ok -ne 'i') { Disconnect-MgGraph | Out-Null; Write-Host "Megszakitva, semmi nem valtozott."; Read-Host "ENTER"; exit }

$uri  = "/v1.0/drives/$($drive.id)/items/$parentId/permissions"
$app  = @{ application = @{ id = $cfg.appId; displayName = "RealPassGAL" } }
$perm = $null
foreach ($field in @("grantedTo", "grantedToV2")) {
    $body = @{ roles = @("write"); $field = $app } | ConvertTo-Json -Depth 5
    try {
        $perm = Invoke-MgGraphRequest -Method POST -Uri $uri -Body $body -ContentType "application/json"
        break
    } catch {
        Write-Host ("  (" + $field + " nem ment: " + $_.Exception.Message.Split([Environment]::NewLine)[0] + ")")
    }
}
if (-not $perm) { Disconnect-MgGraph | Out-Null; throw "A jog megadasa nem sikerult (lasd fent)." }

$cfg | Add-Member -NotePropertyName driveId  -NotePropertyValue $drive.id -Force
$cfg | Add-Member -NotePropertyName folderId -NotePropertyValue $parentId -Force
$cfg | Add-Member -NotePropertyName galName  -NotePropertyValue $name     -Force
$cfg | ConvertTo-Json | Set-Content -Path $cfgPath -Encoding UTF8

Disconnect-MgGraph | Out-Null
Write-Host ""
Write-Host ("KESZ. Jog megadva: " + ($perm.roles -join ',') + " -> " + $path)
Read-Host "ENTER a bezarashoz"
