$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$env:LARK_CONFIG_DIR = Join-Path $repoRoot ".lark"

if (-not (Test-Path (Join-Path $repoRoot "lark.exe"))) {
    throw "lark.exe not found. Build the project first."
}

& (Join-Path $repoRoot "lark.exe") @args
