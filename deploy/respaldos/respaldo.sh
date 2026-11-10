#!/usr/bin/env bash
# Respaldo diario: copia completa de la base de contabb a Cloud Storage, en
# otra región. El bucket guarda cada copia 30 días sin permitir borrarla antes.
. "$(dirname "$0")/comun.sh"

dir=/var/backups/contabb-diario
install -d -m 700 "$dir"
archivo="$dir/contabb-$(date -u +%Y%m%d-%H%M%S).dump"
(umask 077; sudo -u postgres pg_dump -Fc contabb > "$archivo")

curl -fsS -X POST -H "Authorization: Bearer $(token)" -H 'Content-Type: application/octet-stream' \
    --data-binary @"$archivo" \
    "https://storage.googleapis.com/upload/storage/v1/b/$BUCKET/o?uploadType=media&name=$(codificar "contabb/$(basename "$archivo")")" >/dev/null

date -u +%s > "$ESTADO/ultimo-respaldo"
# en el disco quedan las 3 últimas; las demás están en el bucket
ls -1t "$dir"/contabb-*.dump | tail -n +4 | xargs -r rm --
echo "respaldo subido: gs://$BUCKET/contabb/$(basename "$archivo") ($(du -h "$archivo" | cut -f1))"
