# Copyright AGNTCY Contributors (https://github.com/agntcy)
# SPDX-License-Identifier: Apache-2.0
#
# Install dirctl — the AGNTCY Directory CLI (Windows, x64 and ARM64).
# Linux and macOS users: use install.sh.
#
# Usage (Windows PowerShell 5.1 or PowerShell 7+):
#   irm https://raw.githubusercontent.com/agntcy/dir/main/install.ps1 | iex
#
# Environment overrides:
#   DIRCTL_VERSION                      Install a specific version such as 1.9.2 or v1.9.2.
#   DIRCTL_INSTALL_DIR                  Directory to place dirctl.exe
#                                       (default: %LOCALAPPDATA%\Programs\dirctl).
#   DIRCTL_RELEASES_FEED_URL            Override the releases Atom feed URL used to
#                                       resolve the latest version (tried first).
#   DIRCTL_RELEASES_API_URL             Override the GitHub releases API URL used as
#                                       a fallback to resolve the latest version.
#   DIRCTL_RELEASE_DOWNLOAD_BASE_URL    Override the release asset download base URL.
#   GITHUB_TOKEN                        Optional token used for the releases API call
#                                       to avoid anonymous rate limits.
#
# On ARM64 Windows the native arm64 build is installed. Releases published
# before that build existed only carry the amd64 asset, so the script falls
# back to it, which ARM64 Windows runs under emulation.
#
# The dir release does not publish SHA-256 checksum files; integrity relies on
# the HTTPS download. Provenance (SLSA) attestations are attached to each release.

# Everything runs inside a function and fails with `throw`, never `exit`:
# under `irm | iex` the script shares the caller's session, and `exit` would
# close the user's PowerShell window.
function Install-Dirctl {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'

    $repo = 'agntcy/dir'
    $binaryName = 'dirctl'
    $releasePrefix = 'v'

    # Windows PowerShell 5.1 may not offer TLS 1.2 by default; GitHub requires it.
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    # Ask the OS rather than the process: an x64 PowerShell running under
    # emulation on ARM64 Windows reports AMD64 in PROCESSOR_ARCHITECTURE.
    $arch = $null
    try { $arch = [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString() } catch { }
    if (-not $arch) {
        $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    }
    $archName = $arch.ToUpperInvariant()
    if ($archName -eq 'X64' -or $archName -eq 'AMD64') {
        $archs = @('amd64')
    } elseif ($archName -eq 'ARM64') {
        $archs = @('arm64', 'amd64')
    } else {
        throw "unsupported Windows architecture $arch; dirctl is published for x64 and ARM64"
    }

    if ($env:DIRCTL_VERSION) {
        $version = $env:DIRCTL_VERSION -replace "^$releasePrefix", ''
        if (-not $version) { throw 'DIRCTL_VERSION must not be empty' }
        $tag = "$releasePrefix$version"
    } else {
        $feedUrl = if ($env:DIRCTL_RELEASES_FEED_URL) { $env:DIRCTL_RELEASES_FEED_URL } else { "https://github.com/$repo/releases.atom" }
        $apiUrl = if ($env:DIRCTL_RELEASES_API_URL) { $env:DIRCTL_RELEASES_API_URL } else { "https://api.github.com/repos/$repo/releases?per_page=100" }
        $pattern = [regex]::Escape($releasePrefix) + '\d+\.\d+\.\d+'
        $tag = $null

        # Prefer the Atom feed: it is not subject to the anonymous API rate limit.
        try {
            $feed = (Invoke-WebRequest -UseBasicParsing -Uri $feedUrl).Content
            $match = [regex]::Match($feed, "/releases/tag/($pattern)`"")
            if ($match.Success) { $tag = $match.Groups[1].Value }
        } catch { }

        if (-not $tag) {
            $headers = @{}
            if ($env:GITHUB_TOKEN) { $headers['Authorization'] = "Bearer $env:GITHUB_TOKEN" }
            try {
                $releases = Invoke-RestMethod -UseBasicParsing -Uri $apiUrl -Headers $headers
            } catch {
                throw "failed to resolve the latest release from $feedUrl or $apiUrl (set DIRCTL_VERSION to skip this lookup)"
            }
            $tag = $releases | ForEach-Object { $_.tag_name } | Where-Object { $_ -match "^$pattern$" } | Select-Object -First 1
            if (-not $tag) { throw "no $releasePrefix* release found at $apiUrl (set DIRCTL_VERSION to override)" }
        }
        $version = $tag.Substring($releasePrefix.Length)
    }

    $installDir = if ($env:DIRCTL_INSTALL_DIR) { $env:DIRCTL_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "Programs\$binaryName" }
    $baseUrl = if ($env:DIRCTL_RELEASE_DOWNLOAD_BASE_URL) { $env:DIRCTL_RELEASE_DOWNLOAD_BASE_URL } else { "https://github.com/$repo/releases/download" }
    $releaseUrl = "$($baseUrl.TrimEnd('/'))/$tag"

    # Candidate assets, native build first. Each release carries a zip holding
    # dirctl.exe at its root (dirctl-<tag>-windows-<arch>.zip) and a bare binary
    # (dirctl-windows-<arch>), which older releases carry without the zip.
    $candidates = @()
    foreach ($a in $archs) {
        $candidates += , @("$binaryName-$tag-windows-$a.zip", $true)
        $candidates += , @("$binaryName-windows-$a", $false)
    }

    $workDir = Join-Path ([IO.Path]::GetTempPath()) ([IO.Path]::GetRandomFileName())
    New-Item -ItemType Directory -Path $workDir | Out-Null
    try {
        $assetPath = $null
        $assetIsZip = $false
        $downloadError = $null
        for ($i = 0; $i -lt $candidates.Count; $i++) {
            $assetName = $candidates[$i][0]
            $assetIsZip = $candidates[$i][1]
            $assetPath = Join-Path $workDir $assetName
            try {
                Write-Host "==> downloading $assetName"
                Invoke-WebRequest -UseBasicParsing -Uri "$releaseUrl/$assetName" -OutFile $assetPath
                $downloadError = $null
                break
            } catch {
                $downloadError = "release $tag has no asset $assetName ($($_.Exception.Message))"
                if ($i -lt $candidates.Count - 1) {
                    Write-Warning "$downloadError; trying $($candidates[$i + 1][0])"
                }
            }
        }
        if ($downloadError) { throw $downloadError }

        if ($assetIsZip) {
            $extractDir = Join-Path $workDir 'extract'
            Expand-Archive -Path $assetPath -DestinationPath $extractDir
            $binaryPath = Join-Path $extractDir "$binaryName.exe"
            if (-not (Test-Path -PathType Leaf $binaryPath)) {
                throw "release archive did not contain $binaryName.exe"
            }
        } else {
            $binaryPath = $assetPath
        }

        try {
            New-Item -ItemType Directory -Force -Path $installDir | Out-Null
        } catch {
            throw "could not create $installDir; set DIRCTL_INSTALL_DIR to a writable directory"
        }
        $destination = Join-Path $installDir "$binaryName.exe"
        # Stage next to the destination, then rename, so a failed copy never
        # leaves a half-written dirctl.exe behind.
        $staged = Join-Path $installDir ".$binaryName.tmp.$([IO.Path]::GetRandomFileName()).exe"
        Copy-Item -Path $binaryPath -Destination $staged
        Move-Item -Force -Path $staged -Destination $destination
    } finally {
        Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $workDir
    }

    Write-Host "==> installed $binaryName $version to $destination"

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $onPath = @($env:Path -split ';') + @("$userPath" -split ';') | Where-Object { $_.TrimEnd('\') -ieq $installDir.TrimEnd('\') }
    if (-not $onPath) {
        Write-Warning "$installDir is not on PATH"
        Write-Warning "add it for your user with: [Environment]::SetEnvironmentVariable('Path', `"$installDir;`$([Environment]::GetEnvironmentVariable('Path', 'User'))`", 'User')"
        Write-Warning 'then open a new terminal'
    }
}

Install-Dirctl
