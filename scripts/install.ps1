$ErrorActionPreference = "Stop"

$repoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
$runtimeDir = Join-Path $env:LOCALAPPDATA "tether"
$workDir = Join-Path ([Environment]::GetFolderPath("MyDocuments")) "Gemini Local"

New-Item -ItemType Directory -Force -Path $runtimeDir | Out-Null
New-Item -ItemType Directory -Force -Path (Join-Path $runtimeDir "logs") | Out-Null
New-Item -ItemType Directory -Force -Path $workDir | Out-Null

$targetExe = Join-Path $runtimeDir "tether.exe"
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
$prebuilt = Join-Path $repoRoot "dist\tether-windows-$arch.exe"

if (Get-Command go -ErrorAction SilentlyContinue) {
    Push-Location $repoRoot
    try {
        $env:CGO_ENABLED = "0"
        go build -trimpath -ldflags="-s -w" -o $targetExe .\cmd\tether
    } finally {
        Pop-Location
    }
} elseif (Test-Path $prebuilt) {
    Copy-Item -Force $prebuilt $targetExe
} else {
    throw "未找到 Go 编译器，也未找到预编译二进制：$prebuilt"
}

$configPath = Join-Path $runtimeDir "config.json"
if (-not (Test-Path $configPath)) {
    $defaultConfig = @{
        allowedDirectories  = @($workDir)
        writableDirectories = @($workDir)
        logFile             = "./logs/mcp-audit.jsonl"
        maxReadBytes        = 262144
        browserExecution    = "direct"
        desktopApplications = @()
        tasks               = @{
            health_check = @{
                description = "查看本机系统时间"
                command     = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
                args        = @("-NoProfile", "-Command", "Get-Date -Format 'yyyy-MM-dd HH:mm:ss'")
                cwd         = $workDir
                timeoutMs   = 5000
            }
        }
    } | ConvertTo-Json -Depth 6
    Set-Content -Path $configPath -Value $defaultConfig -Encoding UTF8
}

Write-Host ""
Write-Host "Tether installed to: $targetExe"
Write-Host "Config path:         $configPath"
Write-Host "Skill file:          $(Join-Path $repoRoot 'skills\tether\SKILL.md')"
Write-Host ""
Write-Host "你可以直接导入 skills/tether/SKILL.md 使用；如需全局常驻，也可在 Gemini 本地 MCP 中填入：$targetExe"
