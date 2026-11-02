# Detiene la instancia PostgreSQL propia de contabb.
$root = Split-Path -Parent $PSScriptRoot
& 'C:\Program Files\PostgreSQL\16\bin\pg_ctl.exe' -D (Join-Path $root '.pgdata') stop -m fast
