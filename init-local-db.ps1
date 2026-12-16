$ErrorActionPreference = "Stop"

$PgBin = "C:\Program Files\PostgreSQL\16\bin"
if (-not (Test-Path "$PgBin\initdb.exe")) {
    throw "未找到 PostgreSQL 16 ($PgBin)"
}

$DataRoot = "$PSScriptRoot\data"
$PgData   = "$DataRoot\pg16"
$EnvFile  = "$DataRoot\db.local.json"
$PgPort   = 15432
$RedisPort = 16379

New-Item -ItemType Directory -Force -Path $DataRoot | Out-Null

function New-RandomHex([int]$bytes) {
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $buf = New-Object byte[] $bytes
    $rng.GetBytes($buf)
    return ($buf | ForEach-Object { $_.ToString("x2") }) -join ""
}

if (Test-Path $EnvFile) {
    $DbCfg = Get-Content $EnvFile -Raw | ConvertFrom-Json
} else {
    $DbCfg = [PSCustomObject]@{
        pg_port        = $PgPort
        pg_superuser   = "postgres"
        pg_superpass   = (New-RandomHex 16)
        db_name        = "shier_cdk"
        db_user        = "shier_cdk_app"
        db_pass        = (New-RandomHex 20)
        redis_addr     = "127.0.0.1:$RedisPort"
        redis_pass     = (New-RandomHex 20)
    }
    $DbCfg | ConvertTo-Json | Set-Content -Path $EnvFile -Encoding UTF8
}

# 1. Initialize isolated PostgreSQL 16 cluster if not yet initialized
if (-not (Test-Path "$PgData\PG_VERSION")) {
    Write-Host "[PG16] 正在初始化独立 PostgreSQL 16 数据集群 ($PgData)..." -ForegroundColor Cyan
    $pwTmp = "$DataRoot\.pg_super_pw.tmp"
    [System.IO.File]::WriteAllText($pwTmp, $DbCfg.pg_superpass, (New-Object System.Text.UTF8Encoding($false)))
    try {
        & "$PgBin\initdb.exe" -D $PgData -U $DbCfg.pg_superuser -E UTF8 --locale=C --auth=scram-sha-256 --pwfile="$pwTmp" | Out-Host
    } finally {
        Remove-Item $pwTmp -Force -ErrorAction SilentlyContinue
    }

    Add-Content -Path "$PgData\postgresql.conf" -Value @"

# Project-local hardened PostgreSQL 16 settings (mirrors production reference setup)
listen_addresses = '127.0.0.1'
port = $($DbCfg.pg_port)
shared_buffers = 128MB
max_connections = 60
timezone = 'Asia/Shanghai'
log_timezone = 'Asia/Shanghai'
"@
}

# 2. Ensure PostgreSQL 16 cluster is running on 127.0.0.1:15432 (use Start-Process -WindowStyle Hidden so child postgres.exe does not hold PowerShell stdout pipe!)
$env:PGPASSWORD = $DbCfg.pg_superpass
$readyProc = Start-Process -FilePath "$PgBin\pg_isready.exe" -ArgumentList @("-h", "127.0.0.1", "-p", "$($DbCfg.pg_port)", "-q") -Wait -PassThru -WindowStyle Hidden
if ($readyProc.ExitCode -ne 0) {
    Write-Host "[PG16] 正在启动 PostgreSQL 16 服务 (127.0.0.1:$($DbCfg.pg_port))..." -ForegroundColor Cyan
    if (Test-Path "$PgData\postmaster.pid") {
        $checkPg = Start-Process -FilePath "$PgBin\pg_ctl.exe" -ArgumentList @("-D", $PgData, "status") -Wait -PassThru -WindowStyle Hidden
        if ($checkPg.ExitCode -ne 0) {
            Remove-Item "$PgData\postmaster.pid" -Force -ErrorAction SilentlyContinue
        }
    }
    Start-Process -FilePath "$PgBin\pg_ctl.exe" -ArgumentList @("-D", $PgData, "-l", "$DataRoot\postgresql.log", "start") -WindowStyle Hidden | Out-Null
    $pgReady = $false
    for ($i = 0; $i -lt 20; $i++) {
        Start-Sleep -Milliseconds 500
        $chk = Start-Process -FilePath "$PgBin\pg_isready.exe" -ArgumentList @("-h", "127.0.0.1", "-p", "$($DbCfg.pg_port)", "-q") -Wait -PassThru -WindowStyle Hidden
        if ($chk.ExitCode -eq 0) {
            $pgReady = $true
            break
        }
    }
    if (-not $pgReady) {
        throw "PostgreSQL 16 启动超时，请检查 $DataRoot\postgresql.log"
    }
}

# 3. Create application role, shier_cdk database, and apply full PostgreSQL 16 schema
$roleExists = & "$PgBin\psql.exe" -h 127.0.0.1 -p $DbCfg.pg_port -U $DbCfg.pg_superuser -d postgres -tAc "SELECT 1 FROM pg_roles WHERE rolname='$($DbCfg.db_user)'"
if ("$roleExists".Trim() -ne "1") {
    Write-Host "[PG16] 创建应用专属数据库账号 $($DbCfg.db_user)..." -ForegroundColor Cyan
    & "$PgBin\psql.exe" -h 127.0.0.1 -p $DbCfg.pg_port -U $DbCfg.pg_superuser -d postgres -v ON_ERROR_STOP=1 -c "CREATE ROLE $($DbCfg.db_user) LOGIN PASSWORD '$($DbCfg.db_pass)';" | Out-Host
}

$dbExists = & "$PgBin\psql.exe" -h 127.0.0.1 -p $DbCfg.pg_port -U $DbCfg.pg_superuser -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname='$($DbCfg.db_name)'"
if ("$dbExists".Trim() -ne "1") {
    Write-Host "[PG16] 创建业务数据库 $($DbCfg.db_name)..." -ForegroundColor Cyan
    & "$PgBin\psql.exe" -h 127.0.0.1 -p $DbCfg.pg_port -U $DbCfg.pg_superuser -d postgres -v ON_ERROR_STOP=1 -c "CREATE DATABASE $($DbCfg.db_name) OWNER $($DbCfg.db_user) ENCODING 'UTF8';" | Out-Host
}
& "$PgBin\psql.exe" -h 127.0.0.1 -p $DbCfg.pg_port -U $DbCfg.pg_superuser -d $DbCfg.db_name -v ON_ERROR_STOP=1 -c "GRANT ALL ON SCHEMA public TO $($DbCfg.db_user);" | Out-Null
Remove-Item Env:\PGPASSWORD -ErrorAction SilentlyContinue

Write-Host "[OK] 本地 PostgreSQL 16 (127.0.0.1:$($DbCfg.pg_port)/$($DbCfg.db_name)) 已就绪 (由 Go GORM AutoMigrate 自动维护表结构与索引)！" -ForegroundColor Green
