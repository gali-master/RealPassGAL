# RealPassGAL - 2. lepes: alkalmazas regisztralasa a ceges Microsoft 365 fiokban
# Letrehoz: 1 alkalmazast ("RealPassGAL"), 1 jogosultsagot (Files.SelectedOperations.Selected,
# admin jovahagyassal) es 1 titkos kulcsot (2 evig ervenyes).
# A titkos kulcsot NEM irja ki a kepernyore: a Letoltesek mappaba menti egy fajlba.
$ErrorActionPreference = 'Stop'

Write-Host "Bejelentkezes (a bongeszoben, a ceges ADMIN fiokoddal)..."
Connect-MgGraph -Scopes "Application.ReadWrite.All","AppRoleAssignment.ReadWrite.All" -NoWelcome

# 1) alkalmazas + szolgaltatasnev (csak a sajat ceged hasznalhatja)
$app = New-MgApplication -DisplayName "RealPassGAL" -SignInAudience "AzureADMyOrg"
$sp  = New-MgServicePrincipal -AppId $app.AppId
Write-Host "Alkalmazas letrehozva."

# 2) jogosultsag: csak a KIFEJEZETTEN kijelolt fajlok/mappak (alapbol semmihez nem fer hozza)
$graph = Get-MgServicePrincipal -Filter "appId eq '00000003-0000-0000-c000-000000000000'"
$role  = $graph.AppRoles | Where-Object { $_.Value -eq 'Files.SelectedOperations.Selected' -and $_.AllowedMemberTypes -contains 'Application' }
if (-not $role) { throw "A Files.SelectedOperations.Selected jogosultsag nem talalhato." }
New-MgServicePrincipalAppRoleAssignment -ServicePrincipalId $sp.Id -PrincipalId $sp.Id -ResourceId $graph.Id -AppRoleId $role.Id | Out-Null
Write-Host "Jogosultsag megadva (admin jovahagyassal)."

# 3) titkos kulcs, 2 evig ervenyes
$pw = Add-MgApplicationPassword -ApplicationId $app.Id -PasswordCredential @{ DisplayName = "RealPassGAL kulcs"; EndDateTime = (Get-Date).AddYears(2) }

$ctx = Get-MgContext
$out = Join-Path ([Environment]::GetFolderPath('UserProfile')) "Downloads\realpassgal_alkalmazas.json"
[ordered]@{
    tenant  = $ctx.TenantId
    appId   = $app.AppId
    secret  = $pw.SecretText
    lejarat = $pw.EndDateTime.ToString("yyyy-MM-dd")
} | ConvertTo-Json | Set-Content -Path $out -Encoding UTF8

Disconnect-MgGraph | Out-Null
Write-Host ""
Write-Host "KESZ. A kulcs adatai ide kerultek (TITKOS - ne kuldd el senkinek, ne masold be a csevegesbe):"
Write-Host "  Letoltesek\realpassgal_alkalmazas.json"
Read-Host "ENTER a bezarashoz"
