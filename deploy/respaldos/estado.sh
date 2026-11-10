#!/usr/bin/env bash
# Estado de los respaldos, cada 6 horas: el último respaldo tiene menos de 26
# horas, la última prueba de restauración menos de 35 días y el disco está por
# debajo del 85 %. Lo informa a Cloud Monitoring como la métrica
# custom.googleapis.com/contabb/respaldos_ok (1 bien, 0 mal), que alerta por
# correo si vale 0 o si deja de llegar.
. "$(dirname "$0")/comun.sh"

ahora=$(date -u +%s)
respaldo=$(cat "$ESTADO/ultimo-respaldo" 2>/dev/null || echo 0)
restauracion=$(cat "$ESTADO/ultima-restauracion" 2>/dev/null || echo 0)
disco=$(df --output=pcent / | tail -1 | tr -dc 0-9)

ok=1
problemas=""
if [ $((ahora - respaldo)) -gt $((26 * 3600)) ]; then ok=0; problemas+="sin respaldo en 26 horas; "; fi
if [ $((ahora - restauracion)) -gt $((35 * 86400)) ]; then ok=0; problemas+="sin prueba de restauración en 35 días; "; fi
if [ "$disco" -ge 85 ]; then ok=0; problemas+="disco al ${disco} %; "; fi

cat > "$ESTADO/estado.json" <<JSON
{"timeSeries": [{
  "metric": {"type": "custom.googleapis.com/contabb/respaldos_ok"},
  "resource": {"type": "global", "labels": {"project_id": "$PROYECTO"}},
  "points": [{"interval": {"endTime": "$(date -u +%Y-%m-%dT%H:%M:%SZ)"}, "value": {"int64Value": "$ok"}}]
}]}
JSON
curl -fsS -X POST -H "Authorization: Bearer $(token)" -H 'Content-Type: application/json' \
    --data @"$ESTADO/estado.json" "https://monitoring.googleapis.com/v3/projects/$PROYECTO/timeSeries" >/dev/null

if [ "$ok" = 1 ]; then
    echo "respaldos al día (disco al ${disco} %)"
else
    echo "PROBLEMA: $problemas" >&2
fi
