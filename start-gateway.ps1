$ErrorActionPreference = "Stop"

$repoRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$envFile = Join-Path $repoRoot ".lark" ".env"

if (-not $env:LARK_APP_SECRET -and (Test-Path $envFile)) {
    Get-Content $envFile | ForEach-Object {
        if ($_ -match '^\s*([^#][^=]+)=(.*)$') {
            [System.Environment]::SetEnvironmentVariable($matches[1].Trim(), $matches[2].Trim(), "Process")
        }
    }
}

if (-not $env:LARK_APP_SECRET) {
    throw "LARK_APP_SECRET is not set. Put it in .lark/.env as LARK_APP_SECRET=xxx"
}

$codexDir = "C:\Users\yoyoc\AppData\Roaming\npm"
$configDir = Join-Path $repoRoot ".lark"

if (Test-Path $codexDir) {
    $env:PATH = $codexDir + ";" + $env:PATH
}

if (-not (Test-Path $configDir)) {
    New-Item -ItemType Directory -Path $configDir | Out-Null
}

& (Join-Path $repoRoot "run-lark.ps1") gateway serve `
    --agent `
    --agent-workspace $repoRoot `
    --event-log (Join-Path $configDir "gateway-events.jsonl")
