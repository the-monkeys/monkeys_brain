param([switch]$Offline, [string]$Python = "python")
$ErrorActionPreference = "Stop"
$repoRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot "../.."))
$localRoot = Join-Path $repoRoot "local/semantic-topic-model-20261130"
$venvPython = Join-Path $localRoot "venv/Scripts/python.exe"
$env:PIP_CACHE_DIR = Join-Path $localRoot "pip-cache"
$env:PIP_DISABLE_PIP_VERSION_CHECK = "1"
$env:PYTHONDONTWRITEBYTECODE = "1"
$existing = Test-Path -LiteralPath $venvPython
if (-not $existing -and $Offline) { throw "Create the isolated environment online first." }
$interpreter = if ($existing) { $venvPython } else { $Python }
& $interpreter -c "import sys; sys.exit(sys.version_info < (3, 11))"
if ($LASTEXITCODE -ne 0) {
    throw "The filelock security update requires Python 3.11+. Preserve any older venv outside the setup path and run setup.ps1 -Python <path-to-python-3.12>."
}
if (-not $existing) {
    & $Python -m venv (Join-Path $localRoot "venv")
    if ($LASTEXITCODE -ne 0) { throw "venv creation failed" }
}
if (-not $Offline) {
    & $venvPython -m pip install --only-binary=:all: -r (Join-Path $PSScriptRoot "requirements.lock.txt")
    if ($LASTEXITCODE -ne 0) { throw "isolated dependency installation failed" }
    & $venvPython (Join-Path $PSScriptRoot "prepare.py")
    if ($LASTEXITCODE -ne 0) { throw "pinned asset preparation failed" }
} else {
    $verify = "import sys;sys.path.insert(0,sys.argv[1]);import server;server.verify_assets(server.LOCAL/'model-en-minilm');print('English assets verified offline')"
    & $venvPython -c $verify $PSScriptRoot
    if ($LASTEXITCODE -ne 0) { throw "offline asset verification failed" }
}
& $venvPython -m pip check
if ($LASTEXITCODE -ne 0) { throw "dependency check failed" }
& $venvPython -m unittest discover -s $PSScriptRoot -v
if ($LASTEXITCODE -ne 0) { throw "contract tests failed" }
