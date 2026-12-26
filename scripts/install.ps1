# Installs kubectl-neuroops on Windows, from the latest release, and checks its SHA-256.
#   irm https://raw.githubusercontent.com/SamyBaouche/neuroops/main/scripts/install.ps1 | iex
# $env:NEUROOPS_VERSION = "v1.0.0" picks a version, $env:NEUROOPS_BIN_DIR a folder.
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
$releases = "https://github.com/SamyBaouche/neuroops/releases"
$url = if ($env:NEUROOPS_VERSION) { "$releases/download/$env:NEUROOPS_VERSION" } else { "$releases/latest/download" }
$dir = if ($env:NEUROOPS_BIN_DIR) { $env:NEUROOPS_BIN_DIR } else { Join-Path $env:LOCALAPPDATA "neuroops\bin" }
$file = "kubectl-neuroops_windows_$arch.zip"

$tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Invoke-WebRequest -UseBasicParsing "$url/$file" -OutFile "$tmp\$file"
    Invoke-WebRequest -UseBasicParsing "$url/kubectl-neuroops_checksums.txt" -OutFile "$tmp\checksums.txt"
    $line = Get-Content "$tmp\checksums.txt" | Where-Object { $_ -match "\s$([regex]::Escape($file))$" }
    $got = (Get-FileHash "$tmp\$file" -Algorithm SHA256).Hash
    if (-not $line -or ($line -split "\s+")[0] -ne $got) { throw "Wrong checksum for ${file}: nothing installed" }

    Expand-Archive "$tmp\$file" -DestinationPath "$tmp\out"
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    Copy-Item "$tmp\out\kubectl-neuroops.exe" $dir -Force
} finally {
    Remove-Item -Recurse -Force $tmp
}

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (($userPath -split ";") -notcontains $dir) {
    [Environment]::SetEnvironmentVariable("Path", "$userPath;$dir".TrimStart(";"), "User")
}
Write-Host "Installed: $dir\kubectl-neuroops.exe"
Write-Host "Open a new terminal, then try: kubectl neuroops"
