# Install brench from its GitHub release on Windows.
#
#   irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1 | iex
#   & ([scriptblock]::Create((irm .../install.ps1))) -Version v0.2.0 -AddToPath
#   & ([scriptblock]::Create((irm .../install.ps1))) -DryRun
#
# What it does: picks the zip for your CPU, downloads it and checksums.txt from
# the release, checks the SHA-256 and copies brench.exe into the install
# directory. It changes your user PATH only with your consent: -AddToPath (or
# BRENCH_ADD_TO_PATH=1), or a yes at the prompt in an interactive session.
# Nothing else is sent anywhere: no telemetry, no analytics, no install pings.
#
# Parameters (or environment variables):
#   -Version TAG   BRENCH_VERSION        release tag, default: the latest release
#   -Dir DIR       BRENCH_INSTALL_DIR    default: %LOCALAPPDATA%\Programs\brench
#   -AddToPath     BRENCH_ADD_TO_PATH=1  add DIR to the user PATH without asking
#   -NoPath                              never touch the user PATH, do not ask
#   -DryRun                              print what would happen; download and change nothing
#   BRENCH_DOWNLOAD_URL  base URL holding the release assets (mirrors, testing)
#   BRENCH_API_URL       URL answering with the latest release as JSON (tag_name)
#   BRENCH_ALLOW_HTTP=1  testing only: accept plain http:// in the two URLs above
#                        (a local fake release server); otherwise only https is used
[CmdletBinding()]
param(
    [string]$Version = $env:BRENCH_VERSION,
    [string]$Dir = $env:BRENCH_INSTALL_DIR,
    [switch]$AddToPath,
    [switch]$NoPath,
    [switch]$DryRun
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$repo = 'samanx10/brench'

function Write-Step([string]$msg) { [Console]::Error.WriteLine("brench-install: $msg") }

# Downloads use https only. BRENCH_ALLOW_HTTP=1 lets the tests point
# BRENCH_DOWNLOAD_URL / BRENCH_API_URL at a plain-http server on 127.0.0.1;
# never set it for a real install.
function Assert-SafeUrl([string]$url) {
    if ($url -match '^https://') { return }
    if ($url -match '^http://' -and $env:BRENCH_ALLOW_HTTP -eq '1') { return }
    if ($url -match '^http://') { throw "refusing plain-http URL $url (https only; BRENCH_ALLOW_HTTP=1 is for local tests)" }
    throw "not an https URL: $url"
}

if ($AddToPath -and $NoPath) { throw 'pass -AddToPath or -NoPath, not both' }
if ($env:BRENCH_ADD_TO_PATH -eq '1' -and -not $NoPath) { $AddToPath = $true }

# Windows PowerShell 5.1 may default to TLS 1.0.
try { [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12 } catch { Write-Verbose 'TLS 1.2 already enabled' }

$cpu = $env:PROCESSOR_ARCHITECTURE
if ($env:PROCESSOR_ARCHITEW6432) { $cpu = $env:PROCESSOR_ARCHITEW6432 } # 32-bit shell on 64-bit Windows
$arch = switch ($cpu) {
    'AMD64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { throw "no release build for CPU $cpu; build from source: go install github.com/$repo@latest" }
}

if (-not $Version) {
    $api = $env:BRENCH_API_URL
    if (-not $api) { $api = "https://api.github.com/repos/$repo/releases/latest" }
    Assert-SafeUrl $api
    try { $Version = (Invoke-RestMethod -UseBasicParsing -Uri $api).tag_name }
    catch { throw "could not find the latest release at $api (none published yet, offline, or rate-limited); pass -Version vX.Y.Z" }
    if (-not $Version) { throw "no tag_name in the answer from $api; pass -Version vX.Y.Z" }
}
if (-not $Version.StartsWith('v')) { $Version = "v$Version" }
if ($Version -notmatch '^v[0-9][A-Za-z0-9.+-]*$') { throw "not a release tag: $Version (want vX.Y.Z)" }

$base = $env:BRENCH_DOWNLOAD_URL
if (-not $base) { $base = "https://github.com/$repo/releases/download/$Version" }
$base = $base.TrimEnd('/')
Assert-SafeUrl $base
$archive = "brench_$($Version.Substring(1))_windows_$arch.zip"
if (-not $Dir) { $Dir = Join-Path $env:LOCALAPPDATA 'Programs\brench' }
$installed = Join-Path $Dir 'brench.exe'

# The user PATH lives in HKCU\Environment as REG_EXPAND_SZ, often with
# entries such as %USERPROFILE%\AppData\Local\Microsoft\WindowsApps.
# [Environment]::Get/SetEnvironmentVariable(..., 'User') would read it
# expanded and write it back as REG_SZ, freezing those entries; read and write
# the raw value instead. BRENCH_TEST_ENV_KEY (tests only) names another key
# under HKCU, so the tests never touch the real PATH.
$envKeyName = 'Environment'
if ($env:BRENCH_TEST_ENV_KEY) { $envKeyName = $env:BRENCH_TEST_ENV_KEY }

function Get-UserPathRaw {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($envKeyName)
    if (-not $key) { return '' }
    try { return [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames) }
    finally { $key.Close() }
}

function Add-ToUserPath([string]$d) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($envKeyName)
    try {
        $raw = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $entries = @($raw -split ';' | Where-Object { $_ })
        $key.SetValue('Path', (($entries + $d) -join ';'), [Microsoft.Win32.RegistryValueKind]::ExpandString)
    }
    finally { $key.Close() }
    if (-not $env:BRENCH_TEST_ENV_KEY) {
        # Setting and clearing a user variable broadcasts WM_SETTINGCHANGE, so
        # Explorer and terminals opened from it see the new PATH.
        [Environment]::SetEnvironmentVariable('BRENCH_INSTALL_PATH_REFRESH', '1', 'User')
        [Environment]::SetEnvironmentVariable('BRENCH_INSTALL_PATH_REFRESH', $null, 'User')
    }
}

function Test-OnUserPath([string]$d) {
    $userPath = Get-UserPathRaw
    if (-not $userPath) { return $false }
    $want = $d.TrimEnd('\')
    return @($userPath -split ';' | Where-Object { $_ -and ([Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') -ieq $want) }).Count -gt 0
}

if ($DryRun) {
    Write-Step 'dry run: nothing is downloaded or changed'
    Write-Step "release:   $Version (windows/$arch)"
    Write-Step "download:  $base/$archive"
    Write-Step "checksums: $base/checksums.txt (SHA-256 must match)"
    Write-Step "install:   $installed"
    $pathPlan = 'ask (interactive) or leave alone'
    if (Test-OnUserPath $Dir) { $pathPlan = 'already on your user PATH' }
    elseif ($NoPath) { $pathPlan = 'leave alone (-NoPath)' }
    elseif ($AddToPath) { $pathPlan = 'add to your user PATH (-AddToPath)' }
    Write-Step "PATH:      $pathPlan"
    return
}

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("brench-install-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Write-Step "downloading $archive ($Version)"
    $zip = Join-Path $tmp $archive
    $sums = Join-Path $tmp 'checksums.txt'
    foreach ($f in @(@("$base/$archive", $zip), @("$base/checksums.txt", $sums))) {
        try { Invoke-WebRequest -UseBasicParsing -Uri $f[0] -OutFile $f[1] }
        catch { throw "download failed: $($f[0]) ($($_.Exception.Message)); does release $Version exist?" }
    }

    $want = $null
    foreach ($line in Get-Content $sums) {
        $parts = $line -split '\s+', 2
        if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $archive) { $want = $parts[0].ToLower() }
    }
    if (-not $want) { throw "$archive is not listed in checksums.txt" }
    $got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLower()
    if ($want -ne $got) { throw "checksum mismatch for ${archive}: want $want, got $got (nothing installed)" }
    Write-Step "checksum ok ($got)"

    Expand-Archive -Path $zip -DestinationPath (Join-Path $tmp 'x') -Force
    $exe = Join-Path $tmp 'x\brench.exe'
    if (-not (Test-Path $exe)) { throw "brench.exe not found in $archive" }

    New-Item -ItemType Directory -Force -Path $Dir | Out-Null
    try { Copy-Item -Force $exe $installed }
    catch { throw "could not write $installed ($($_.Exception.Message)); is brench running? Close it, or pass -Dir" }
    Write-Step "installed $(& $installed version) to $installed"
}
finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}

if (Test-OnUserPath $Dir) {
    Write-Step 'next: brench quickstart'
    return
}
if (-not $AddToPath -and -not $NoPath -and [Environment]::UserInteractive -and -not [Console]::IsInputRedirected) {
    $answer = Read-Host "brench-install: add $Dir to your user PATH so 'brench' works in new terminals? [Y/n]"
    $AddToPath = ($answer -eq '' -or $answer -match '^(y|yes)$')
}
if ($AddToPath) {
    Add-ToUserPath $Dir
    $env:Path = "$env:Path;$Dir"
    Write-Step "added $Dir to your user PATH (open a new terminal to pick it up)"
    Write-Step 'next: brench quickstart'
}
else {
    Write-Step "PATH not changed. Run it as `"$installed`", or add the folder later:"
    Write-Step '  rerun this installer with -AddToPath, or Settings > System > About > Advanced system settings > Environment Variables'
    Write-Step "next: & `"$installed`" quickstart"
}
