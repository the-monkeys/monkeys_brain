param([int]$Port = 19259)
$ErrorActionPreference = "Stop"
if ($Port -lt 1024 -or $Port -gt 65535) { throw "Choose an unprivileged port." }
$repoRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot "../.."))
$localRoot = Join-Path $repoRoot "local/semantic-topic-model-20261130"
$venvPython = Join-Path $localRoot "venv/Scripts/python.exe"
$artifacts = Join-Path $localRoot "artifacts"
[IO.Directory]::CreateDirectory($artifacts) | Out-Null
if (Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue) { throw "Port is already in use; no process was stopped." }
if (-not (Test-Path -LiteralPath $venvPython)) { throw "Run setup.ps1 first." }
$env:PYTHONDONTWRITEBYTECODE = "1"
$started = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds() / 1000.0
$serverFile = Join-Path $PSScriptRoot "server.py"
$process = Start-Process -WindowStyle Hidden -FilePath $venvPython -ArgumentList @("-u", ('"' + $serverFile + '"'), "--port", "$Port") -WorkingDirectory $repoRoot -RedirectStandardOutput (Join-Path $artifacts "server.stdout.log") -RedirectStandardError (Join-Path $artifacts "server.stderr.log") -PassThru
$deadline = [DateTime]::UtcNow.AddSeconds(30)
while ([DateTime]::UtcNow -lt $deadline) {
    $statePath = Join-Path $artifacts "server-state.json"
    if (Test-Path -LiteralPath $statePath) {
        try { $state = Get-Content -Raw -LiteralPath $statePath | ConvertFrom-Json } catch { $state = $null }
        if ($state -and $state.phase -eq "ready" -and $state.started_at -ge $started) {
            $listener = Get-NetTCPConnection -LocalAddress "127.0.0.1" -LocalPort $Port -State Listen -ErrorAction SilentlyContinue
            if ($listener -and $listener.OwningProcess -eq $state.pid) {
                $state | ConvertTo-Json -Depth 5
                return
            }
        }
    }
    if ($process.HasExited) { throw "Helper exited; inspect only its scoped artifacts." }
    Start-Sleep -Milliseconds 100
}
throw "Helper readiness timeout; inspect scoped state. No unrelated processes were changed."
