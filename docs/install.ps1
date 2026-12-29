# Installs the latest neoharness release to $env:BIN (default ~\.local\bin):
#   irm https://mahammadagayev.github.io/neoharness/install.ps1 | iex
# Set $env:VERSION to a tag, such as v0.1.1, for another release.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads slow

    $bin = if ($env:BIN) { $env:BIN } else { Join-Path $HOME '.local\bin' }
    $releases = 'https://github.com/MahammadAgayev/neoharness/releases'
    $url = if ($env:VERSION) { "$releases/download/$env:VERSION" } else { "$releases/latest/download" }
    $arch = if ('ARM64' -in $env:PROCESSOR_ARCHITECTURE, $env:PROCESSOR_ARCHITEW6432) { 'arm64' } else { 'amd64' }

    $tmp = Join-Path ([IO.Path]::GetTempPath()) "neoharness-$([Guid]::NewGuid())"
    New-Item -ItemType Directory -Force $bin, $tmp | Out-Null
    try {
        Invoke-WebRequest -UseBasicParsing "$url/checksums.txt" -OutFile "$tmp\checksums.txt"
        $line = Select-String -Path "$tmp\checksums.txt" -Pattern "-windows-$arch\.zip$"
        if (-not $line) { throw "the release has no windows-$arch build" }
        $sum, $file = $line.Line -split '\s+'

        Write-Host "downloading $($file -replace '\.zip$')"
        Invoke-WebRequest -UseBasicParsing "$url/$file" -OutFile "$tmp\$file"
        if ((Get-FileHash "$tmp\$file" -Algorithm SHA256).Hash -ne $sum) { throw "the checksum of $file does not match" }
        Expand-Archive "$tmp\$file" $tmp

        # Windows does not replace a program that runs, but it can rename it.
        $exe = Join-Path $bin 'neoharness.exe'
        Remove-Item "$exe.old" -Force -ErrorAction SilentlyContinue
        if (Test-Path $exe) { Move-Item $exe "$exe.old" -Force }
        Move-Item "$tmp\$($file -replace '\.zip$')\neoharness.exe" $exe
        Remove-Item "$exe.old" -Force -ErrorAction SilentlyContinue
        Write-Host "installed $exe"
    } finally {
        Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }

    if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
        Write-Host "`nneoharness needs Git for Windows: https://git-scm.com/download/win"
    }
    if (-not (Get-Command claude, opencode -ErrorAction SilentlyContinue)) {
        Write-Host "`nneoharness runs Claude Code or OpenCode. Install one of them first:"
        Write-Host '  https://code.claude.com/docs/en/setup or https://opencode.ai'
    } elseif (-not (Get-Command claude -ErrorAction SilentlyContinue)) {
        Write-Host "`nClaude Code is the default agent. To use OpenCode, put this in ~\.neoharness\init.lua:"
        Write-Host '  require("neoharness").setup({ sessions = "opencode" })'
    }
    if ($bin -notin ($env:Path -split ';')) {
        Write-Host "`n$bin is not on your Path. Add it to your user Path; for this window, run:"
        Write-Host "  `$env:Path += ';$bin'"
    }
    Write-Host "`nRun neoharness from a project folder."
}
