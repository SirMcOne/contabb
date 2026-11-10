#!/usr/bin/env bash
# Prueba mensual de restauración: baja del bucket el último respaldo, lo
# restaura en una base aparte y comprueba que trae el esquema y los datos de
# la base en uso. La base de prueba se borra al terminar.
. "$(dirname "$0")/comun.sh"

prueba=contabb_prueba_restauracion
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"; sudo -u postgres dropdb --if-exists "$prueba" >/dev/null 2>&1 || true' EXIT
chmod 755 "$tmp"

tk=$(token)
ultimo=$(curl -fsS -H "Authorization: Bearer $tk" \
    "https://storage.googleapis.com/storage/v1/b/$BUCKET/o?prefix=contabb/&fields=items(name)" |
    python3 -c 'import json, sys; print(max(i["name"] for i in json.load(sys.stdin)["items"]))')
curl -fsS -H "Authorization: Bearer $tk" -o "$tmp/r.dump" \
    "https://storage.googleapis.com/storage/v1/b/$BUCKET/o/$(codificar "$ultimo")?alt=media"
chmod 644 "$tmp/r.dump"

sudo -u postgres dropdb --if-exists "$prueba"
sudo -u postgres createdb "$prueba"
sudo -u postgres pg_restore --exit-on-error --no-owner -d "$prueba" "$tmp/r.dump"

consulta="SELECT (SELECT max(version) FROM schema_migrations), (SELECT count(*) FROM licencias), (SELECT count(*) FROM empresas)"
restaurada=$(sudo -u postgres psql -d "$prueba" -Atc "$consulta")
en_uso=$(sudo -u postgres psql -d contabb -Atc "$consulta")
# la base en uso puede haber crecido desde el respaldo, nunca tener menos
python3 - "$restaurada" "$en_uso" <<'PY'
import sys
r, u = [list(map(int, x.split("|"))) for x in sys.argv[1:3]]
if r[0] != u[0] or r[1] < 1 or r[1] > u[1] or r[2] > u[2]:
    sys.exit(f"la restauración no coincide: respaldo {r}, base en uso {u}")
PY

date -u +%s > "$ESTADO/ultima-restauracion"
echo "restauración correcta de $ultimo: migración, licencias y empresas = $restaurada"
