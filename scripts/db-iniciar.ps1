# Inicia la instancia PostgreSQL propia de contabb (puerto 5434, datos en .pgdata).
# Úselo después de reiniciar Windows.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$pg = 'C:\Program Files\PostgreSQL\16\bin\pg_ctl.exe'
& $pg -D (Join-Path $root '.pgdata') status *> $null
if ($LASTEXITCODE -eq 0) { Write-Host 'PostgreSQL de contabb ya está en ejecución.'; exit 0 }
Start-Process -FilePath $pg -WindowStyle Hidden -ArgumentList @(
    '-D', (Join-Path $root '.pgdata'),
    '-o', '"-p 5434 -c listen_addresses=127.0.0.1"',
    '-l', (Join-Path $root '.pgdata\server.log'),
    'start')
Start-Sleep -Seconds 2
& $pg -D (Join-Path $root '.pgdata') status
