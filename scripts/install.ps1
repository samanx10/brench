# Install brench from its GitHub release on Windows.
#
#   irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1 | iex
#   & ([scriptblock]::Create((irm .../install.ps1))) -Version v0.2.0 -Dir C:\tools
#
# What it does: picks the zip for your CPU, downloads it and checksums.txt from
# the release, checks the SHA-256, copies brench.exe into the install directory
# and adds that directory to your user PATH. Nothing else is sent anywhere: no
# telemetry, no analytics, no install pings.
#
# Parameters (or environment variables):
#   -Version TAG   BRENCH_VERSION      release tag, default: the latest release
#   -Dir DIR       BRENCH_INSTALL_DIR  default: %LOCALAPPDATA%\Programs\brench
#   -NoPath                            do not touch the user PATH
#   BRENCH_DOWNLOAD_URL  base URL holding the release assets (mirrors, testing)
[CmdletBinding()]
param(
    [string]$Version = $env:BRENCH_VERSION,
    [string]$Dir = $env:BRENCH_INSTALL_DIR,
    [switch]$NoPath
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$repo = 'samanx10/brench'

function Say([string]$msg) { Write-Host "brench-install: $msg" }

# Windows PowerShell 5.1 may default to TLS 1.0.
try { [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12 } catch {}

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { throw "unsupported CPU $env:PROCESSOR_ARCHITECTURE; build from source: go install github.com/$repo@latest" }
}

if (-not $Version) {
    $rel = Invoke-RestMethod -UseBasicParsing -Uri "https://api.github.com/repos/$repo/releases/latest"
    $Version = $rel.tag_name
    if (-not $Version) { throw 'could not find the latest release; pass -Version vX.Y.Z' }
}
if (-not $Version.StartsWith('v')) { $Version = "v$Version" }

$base = $env:BRENCH_DOWNLOAD_URL
if (-not $base) { $base = "https://github.com/$repo/releases/download/$Version" }
$archive = "brench_$($Version.Substring(1))_windows_$arch.zip"

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("brench-install-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Say "downloading $archive ($Version)"
    $zip = Join-Path $tmp $archive
    $sums = Join-Path $tmp 'checksums.txt'
    foreach ($f in @(@("$base/$archive", $zip), @("$base/checksums.txt", $sums))) {
        try { Invoke-WebRequest -UseBasicParsing -Uri $f[0] -OutFile $f[1] }
        catch { throw "download failed: $($f[0]) ($($_.Exception.Message))" }
    }

    $want = $null
    foreach ($line in Get-Content $sums) {
        $parts = $line -split '\s+', 2
        if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $archive) { $want = $parts[0].ToLower() }
    }
    if (-not $want) { throw "$archive is not listed in checksums.txt" }
    $got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLower()
    if ($want -ne $got) { throw "checksum mismatch for ${archive}: want $want, got $got" }
    Say "checksum ok ($got)"

    Expand-Archive -Path $zip -DestinationPath (Join-Path $tmp 'x') -Force
    $exe = Join-Path $tmp 'x\brench.exe'
    if (-not (Test-Path $exe)) { throw "brench.exe not found in $archive" }

    if (-not $Dir) { $Dir = Join-Path $env:LOCALAPPDATA 'Programs\brench' }
    New-Item -ItemType Directory -Force -Path $Dir | Out-Null
    Copy-Item -Force $exe (Join-Path $Dir 'brench.exe')
    $installed = Join-Path $Dir 'brench.exe'
    Say "installed $(& $installed version) to $installed"

    if (-not $NoPath) {
        $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        $entries = @()
        if ($userPath) { $entries = $userPath -split ';' | Where-Object { $_ } }
        if ($entries -notcontains $Dir) {
            [Environment]::SetEnvironmentVariable('Path', (($entries + $Dir) -join ';'), 'User')
            $env:Path = "$env:Path;$Dir"
            Say "added $Dir to your user PATH (open a new terminal to pick it up)"
        }
    }
}
finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
