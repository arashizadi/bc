<#
.SYNOPSIS
  Builds an MSIX package of bc for the Microsoft Store.
.DESCRIPTION
  The package is not signed: the Store signs it after certification, so no certificate is
  needed. Take IdentityName, Publisher and PublisherDisplayName from Partner Center
  (your app > Product identity); the Store refuses a package whose values differ.
  Needs Go and the Windows SDK. The packages end up in dist\msix.
.EXAMPLE
  ./packaging/msix/build.ps1 -Version 1.0.0 -IdentityName 12345Name.BoldCommander -Publisher 'CN=...' -PublisherDisplayName 'Your Name'
#>
[CmdletBinding()]
param(
    # Three numbers; the Store keeps the fourth for itself.
    [Parameter(Mandatory)] [ValidatePattern('^\d+\.\d+\.\d+$')] [string] $Version,
    [Parameter(Mandatory)] [ValidatePattern('^[A-Za-z0-9.-]{3,50}$')] [string] $IdentityName,
    [Parameter(Mandatory)] [ValidatePattern('^CN=')] [string] $Publisher,
    [Parameter(Mandatory)] [string] $PublisherDisplayName,
    [string] $DisplayName = 'Bold Commander',
    [ValidateSet('x64', 'arm64')] [string[]] $Arch = @('x64', 'arm64'),
    [string] $OutDir
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
if (-not $OutDir) { $OutDir = Join-Path $root 'dist\msix' }

if ([int]$Version.Split('.')[0] -eq 0) { throw 'The Store needs a version of 1.0.0 or higher.' }
foreach ($n in $Version.Split('.')) { if ([int]$n -gt 65535) { throw "Version numbers go up to 65535, not $n." } }

function Invoke-Tool([string] $Exe, [string[]] $Arguments) {
    $out = & $Exe @Arguments 2>&1
    if ($LASTEXITCODE -ne 0) { throw "$(Split-Path $Exe -Leaf) failed ($LASTEXITCODE):`n$($out -join "`n")" }
}

$hostArch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
$bin = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin\10.*" -Directory -ErrorAction SilentlyContinue |
    Sort-Object { [version]$_.Name } -Descending |
    ForEach-Object { Join-Path $_.FullName $hostArch } |
    Where-Object { (Test-Path "$_\makeappx.exe") -and (Test-Path "$_\makepri.exe") } | Select-Object -First 1
if (-not $bin) { throw 'makeappx.exe not found: install the Windows SDK (winget install Microsoft.WindowsSDK.10.0.26100).' }

Add-Type -AssemblyName System.Drawing
function New-Logo([string] $Path, [int] $Size, [double] $Fill) {
    # The icon scaled to $Fill of a transparent square.
    $src = [System.Drawing.Image]::FromFile((Join-Path $root 'assets\icons\png\bc-1024.png'))
    $bmp = [System.Drawing.Bitmap]::new($Size, $Size, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    try {
        $g.InterpolationMode = 'HighQualityBicubic'
        $g.PixelOffsetMode = 'HighQuality'
        $w = [math]::Round($Size * $Fill); $o = ($Size - $w) / 2
        $g.DrawImage($src, [System.Drawing.RectangleF]::new($o, $o, $w, $w))
        $bmp.Save($Path, [System.Drawing.Imaging.ImageFormat]::Png)
    } finally { $g.Dispose(); $bmp.Dispose(); $src.Dispose() }
}

New-Item -ItemType Directory -Force $OutDir | Out-Null
$saved = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
$packages = @()
Push-Location $root
try {
    # The licenses of the libraries inside bc.exe, which must travel with it.
    $notices = Join-Path $OutDir 'THIRD_PARTY_NOTICES.txt'
    $text = & go run ./tools/notices
    if ($LASTEXITCODE -ne 0) { throw 'Collecting the third-party licenses failed.' }
    [System.IO.File]::WriteAllLines($notices, [string[]]$text)

    foreach ($a in $Arch) {
        $stage = Join-Path $OutDir "stage-$a"
        if (Test-Path $stage) { Remove-Item $stage -Recurse -Force -Confirm:$false }
        New-Item -ItemType Directory -Force (Join-Path $stage 'Assets') | Out-Null

        $env:GOOS = 'windows'; $env:CGO_ENABLED = '0'
        $env:GOARCH = if ($a -eq 'x64') { 'amd64' } else { 'arm64' }
        Invoke-Tool 'go' @('build', '-trimpath', '-ldflags', '-s -w', '-o', (Join-Path $stage 'bc.exe'), './cmd/bc')

        Copy-Item (Join-Path $root 'LICENSE') (Join-Path $stage 'LICENSE.txt')
        Copy-Item $notices $stage

        New-Logo (Join-Path $stage 'Assets\StoreLogo.png') 50 1
        foreach ($s in 100, 200, 400) {
            New-Logo (Join-Path $stage "Assets\Square150x150Logo.scale-$s.png") (150 * $s / 100) 0.5
            New-Logo (Join-Path $stage "Assets\Square44x44Logo.scale-$s.png") (44 * $s / 100) 1
        }
        foreach ($s in 16, 24, 32, 48, 256) {
            # "unplated": without a coloured square behind it, on the taskbar.
            New-Logo (Join-Path $stage "Assets\Square44x44Logo.targetsize-$s.png") $s 1
            Copy-Item (Join-Path $stage "Assets\Square44x44Logo.targetsize-$s.png") (Join-Path $stage "Assets\Square44x44Logo.targetsize-${s}_altform-unplated.png")
        }

        $xml = Get-Content (Join-Path $PSScriptRoot 'AppxManifest.xml') -Raw
        $fields = @{ IdentityName = $IdentityName; Publisher = $Publisher; Version = "$Version.0"; Arch = $a
            DisplayName = $DisplayName; PublisherDisplayName = $PublisherDisplayName }
        foreach ($k in $fields.Keys) {
            $xml = $xml.Replace("{{$k}}", [System.Security.SecurityElement]::Escape($fields[$k]))
        }
        [System.IO.File]::WriteAllText((Join-Path $stage 'AppxManifest.xml'), $xml)

        $pri = Join-Path $OutDir "priconfig-$a.xml"
        Invoke-Tool "$bin\makepri.exe" @('createconfig', '/cf', $pri, '/dq', 'en-US', '/o')
        Invoke-Tool "$bin\makepri.exe" @('new', '/pr', $stage, '/cf', $pri, '/of', (Join-Path $stage 'resources.pri'), '/mn', (Join-Path $stage 'AppxManifest.xml'), '/o')
        Remove-Item $pri -Confirm:$false

        $msix = Join-Path $OutDir "bc_${Version}_$a.msix"
        Invoke-Tool "$bin\makeappx.exe" @('pack', '/d', $stage, '/p', $msix, '/o')
        $packages += $msix
    }
} finally {
    Pop-Location
    foreach ($k in $saved.Keys) { Set-Item "env:$k" $saved[$k] }
}
$packages
