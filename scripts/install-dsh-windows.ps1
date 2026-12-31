# Install the Multica CLI used by native DSH on Windows.
# Use multica-windows-amd64.zip and its .sha256 beside this script when present.
$ErrorActionPreference = "Stop"

if (-not [Environment]::Is64BitOperatingSystem -or $env:PROCESSOR_ARCHITECTURE -ne "AMD64") {
  throw "This installer requires 64-bit Windows on x64."
}

$release = "dsh-v0.17.4-windows"
$asset = "multica-windows-amd64.zip"
$base = if ($env:MULTICA_DSH_BASE_URL) {
  $env:MULTICA_DSH_BASE_URL.TrimEnd("/")
} else {
  "https://github.com/keepcrazy/multica/releases/download/$release"
}
$dir = Join-Path (Join-Path $env:LOCALAPPDATA "multica-dsh") $release
$tmp = Join-Path $dir (".install." + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmp -Force | Out-Null

try {
  $zip = Join-Path $tmp $asset
  $sha = "$zip.sha256"
  $localZip = if ($PSScriptRoot) { Join-Path $PSScriptRoot $asset } else { $null }
  if ($localZip -and (Test-Path -LiteralPath $localZip)) {
    Copy-Item -LiteralPath $localZip -Destination $zip
    $localSha = "$localZip.sha256"
    if (-not (Test-Path -LiteralPath $localSha)) {
      throw "Missing checksum file: $localSha"
    }
    Copy-Item -LiteralPath $localSha -Destination $sha
  } else {
    Invoke-WebRequest -UseBasicParsing -Uri "$base/$asset" -OutFile $zip
    Invoke-WebRequest -UseBasicParsing -Uri "$base/$asset.sha256" -OutFile $sha
  }

  $expected = ((Get-Content -Raw -LiteralPath $sha).Trim() -split "\s+")[0].ToLowerInvariant()
  $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash.ToLowerInvariant()
  if ($actual -ne $expected) {
    throw "Multica download checksum did not match."
  }

  Expand-Archive -LiteralPath $zip -DestinationPath $tmp -Force
  $source = Join-Path $tmp "multica.exe"
  if (-not (Test-Path -LiteralPath $source)) {
    throw "multica.exe not found in archive."
  }
  Move-Item -LiteralPath $source -Destination (Join-Path $dir "multica.exe") -Force
  Write-Output "Installed $(Join-Path $dir 'multica.exe')"
} finally {
  Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
