param([string]$GoExe,[switch]$SourceZip,[switch]$Preview,[string]$OutputDirectory)
$ErrorActionPreference = 'Stop'

if ($OutputDirectory) { $OutputDirectory = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDirectory) }
Push-Location $PSScriptRoot
try {
    if (!$GoExe) {
        $workspaceGo = Join-Path $PSScriptRoot '.build/go/bin/go.exe'
        $baseGo = Join-Path $PSScriptRoot '../DotaReplayAnalyzer/.build/go/bin/go.exe'
        $GoExe = if (Test-Path -LiteralPath $workspaceGo) { $workspaceGo } elseif (Test-Path -LiteralPath $baseGo) { $baseGo } else { (Get-Command go -ErrorAction Stop).Source }
    }
    $build = Join-Path $PSScriptRoot '.build'
    $dist = if ($OutputDirectory) { $OutputDirectory } else { Join-Path $PSScriptRoot 'dist' }
    $stamp = [Guid]::NewGuid().ToString('N')
    $stage = Join-Path $build ('stage-' + $stamp)
    $licenses = Join-Path $stage 'Licenses'
    New-Item -ItemType Directory -Force -Path $dist,$licenses | Out-Null
    if (!$env:GOMODCACHE) {
        $baseModules = Join-Path $PSScriptRoot '../DotaReplayAnalyzer/.build/gomod'
        $env:GOMODCACHE = if (Test-Path -LiteralPath $baseModules) { (Resolve-Path -LiteralPath $baseModules).Path } else { Join-Path $build 'gomod' }
    }
    if (!$env:GOCACHE) { $env:GOCACHE = Join-Path $build 'gocache' }
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'

    & $GoExe mod download
    if ($LASTEXITCODE -ne 0) { throw 'Dependency download failed.' }
    $version = [regex]::Match((Get-Content -LiteralPath 'pet_config.go' -Raw), '(?m)^const petVersion = "(\d+\.\d+\.\d+)"').Groups[1].Value
    if (!$version) { throw 'Could not read the release version from pet_config.go.' }
    $product = "Dota2-ReplayPet-$version"
    if ($Preview) { $product += '-Preview' }
    $linkFlags = if ($Preview) { '-s -w -H=windowsgui -X main.petEdition=preview' } else { '-s -w -H=windowsgui' }
    $exe = Join-Path $stage ($product + '.exe')
    if (!(Test-Path -LiteralPath (Join-Path $PSScriptRoot 'appicon_windows_amd64.syso') -PathType Leaf)) { throw 'The Windows app icon resource is missing. See README for icon generation.' }
    & $GoExe build -mod=readonly -trimpath -buildvcs=false -ldflags $linkFlags -o $exe .
    if ($LASTEXITCODE -ne 0) { throw 'Windows x64 build failed.' }

    $goRoot = (& $GoExe env GOROOT).Trim()
    Copy-Item -LiteralPath (Join-Path $goRoot 'LICENSE') -Destination (Join-Path $licenses 'Go.txt')
    $dependencies = [ordered]@{
        'github.com/dotabuff/manta' = 'Manta'
        'github.com/klauspost/compress' = 'Klauspost-Compress'
        'github.com/davecgh/go-spew' = 'Go-Spew'
        'github.com/golang/protobuf' = 'Golang-Protobuf'
        'github.com/golang/snappy' = 'Snappy'
        'google.golang.org/protobuf' = 'Google-Protobuf'
    }
    foreach ($module in $dependencies.Keys) {
        $modulePath = (& $GoExe list -m -f '{{.Dir}}' $module).Trim()
        if ($LASTEXITCODE -ne 0 -or !$modulePath) { throw "Unable to find $module." }
        Copy-Item -LiteralPath (Join-Path $modulePath 'LICENSE') -Destination (Join-Path $licenses ($dependencies[$module] + '.txt'))
        if ($module -eq 'github.com/klauspost/compress') {
            Copy-Item -LiteralPath (Join-Path $modulePath 'zstd/internal/xxhash/LICENSE.txt') -Destination (Join-Path $licenses 'xxHash.txt')
        }
    }
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'licenses/dotaconstants.txt') -Destination $licenses
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'licenses/pet-audio.txt') -Destination $licenses
    if ($Preview) {
        Copy-Item -LiteralPath 'QUICKSTART.txt','ASSETS.md','TESTING.md' -Destination $stage
    } else {
        Copy-Item -LiteralPath 'release/QUICKSTART.txt' -Destination $stage
    }

    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = Join-Path $dist ($product + '-Windows-x64.zip')
    $temporaryZip = Join-Path $build ('pending-' + $stamp + '.zip')
    [IO.Compression.ZipFile]::CreateFromDirectory($stage,$temporaryZip,[IO.Compression.CompressionLevel]::Optimal,$false)
    Move-Item -LiteralPath $temporaryZip -Destination $zip -Force
    Write-Output "ZIP $zip"
    $sha256 = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash
    Write-Output "SHA256 $sha256"
    if ($SourceZip) {
        $sourceStage=Join-Path $build ('source-' + $stamp)
        New-Item -ItemType Directory -Path $sourceStage | Out-Null
        $sourceFiles=@('assets','cmd','licenses','release','build.ps1','appicon_windows_amd64.syso','go.mod','go.sum','.gitignore','README.md','ASSETS.md','TESTING.md','QUICKSTART.txt')
        foreach ($item in $sourceFiles) { Copy-Item -LiteralPath $item -Destination $sourceStage -Recurse }
        Get-ChildItem -File '*.go' | Copy-Item -Destination $sourceStage
        $source=Join-Path $dist ($product + '-Source.zip')
        $sourceTemp=Join-Path $build ('pending-src-' + $stamp + '.zip')
        [IO.Compression.ZipFile]::CreateFromDirectory($sourceStage,$sourceTemp,[IO.Compression.CompressionLevel]::Optimal,$false)
        Move-Item -LiteralPath $sourceTemp -Destination $source -Force
        Write-Output "SOURCE $source"
    }
} finally {
    Pop-Location
}
