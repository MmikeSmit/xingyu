$ErrorActionPreference = "Stop"

# 1. Initialize & start local PostgreSQL 16 cluster (127.0.0.1:15432)
& "$PSScriptRoot\init-local-db.ps1"
$DbCfg = Get-Content "$PSScriptRoot\data\db.local.json" -Raw | ConvertFrom-Json

Write-Host "=== 2. 构建安全加固版兑换站前端 (Vue 3 + Vite) ===" -ForegroundColor Cyan
Push-Location "$PSScriptRoot\frontend"
npm run build
Pop-Location

Write-Host "=== 3. 编译 Go 核销主服务与本地 Redis 7 RESP 服务 ===" -ForegroundColor Cyan
Push-Location "$PSScriptRoot\backend"
go build -o localredis.exe ./cmd/localredis
go build -o server.exe ./cmd/server
Pop-Location

# Configure PostgreSQL 16 + Redis 7 TCP environment variables (identical to production architecture!)
$env:DB_DRIVER = "postgres"
$env:DATABASE_URL = "host=127.0.0.1 user=$($DbCfg.db_user) password=$($DbCfg.db_pass) dbname=$($DbCfg.db_name) port=$($DbCfg.pg_port) sslmode=disable TimeZone=Asia/Shanghai"
$env:LOCAL_REDIS_ADDR = $DbCfg.redis_addr
$env:REDIS_ADDR = $DbCfg.redis_addr
$env:REDIS_PASSWORD = $DbCfg.redis_pass

if (-not $env:CDK_PARTNER_SECRET) {
    $env:CDK_PARTNER_SECRET = "sec_local_dual_bridge_2026_hmac_key"
}
$env:CDK_DEFAULT_PARTNER_SECRET = $env:CDK_PARTNER_SECRET
$env:CDK_API_URL = "http://127.0.0.1:8080"
$env:CDK_PUBLIC_URL = "http://127.0.0.1:8080"
$env:CDK_PARTNER_KEY = "dujiao_mall_primary"
$env:STORE_MODE = "direct"

Write-Host "=== 4. 启动 Redis 7 服务 + XXX商城 + Go 核销站 (PostgreSQL 16 + Redis 架构) ===" -ForegroundColor Green
Write-Host "  [PostgreSQL 16] 127.0.0.1:$($DbCfg.pg_port) / $($DbCfg.db_name)"
Write-Host "  [Redis 7 TCP]   $($DbCfg.redis_addr) (启用 AUTH 密码鉴权)"
Write-Host "  [XXX商城前台]  http://127.0.0.1:4187/ (店主后台: http://127.0.0.1:4187/admin)"
Write-Host "  [兑换站前台]    http://127.0.0.1:8080/ (运营后台: http://127.0.0.1:8080/ops)"

$redisJob = Start-Process -FilePath "$PSScriptRoot\backend\localredis.exe" -WorkingDirectory "$PSScriptRoot\backend" -PassThru -NoNewWindow
Start-Sleep -Milliseconds 600
$storeJob = Start-Process -FilePath "node" -ArgumentList "server.js" -WorkingDirectory "$PSScriptRoot\storefront" -PassThru -NoNewWindow

try {
    Push-Location "$PSScriptRoot\backend"
    .\server.exe
} finally {
    Pop-Location
    if ($storeJob -and -not $storeJob.HasExited) {
        Stop-Process -Id $storeJob.Id -Force -ErrorAction SilentlyContinue
    }
    if ($redisJob -and -not $redisJob.HasExited) {
        Stop-Process -Id $redisJob.Id -Force -ErrorAction SilentlyContinue
    }
}
