# Funciones comunes de los respaldos de contabb. Lo cargan los demás scripts.
# /etc/contabb/respaldos.env define BUCKET (Cloud Storage, en otra región) y
# PROYECTO (Google Cloud).
set -euo pipefail
. /etc/contabb/respaldos.env
ESTADO=/var/lib/contabb-respaldos
install -d -m 700 "$ESTADO"

# token de la cuenta de servicio de la VM (alcance cloud-platform)
token() {
    curl -fsS -H 'Metadata-Flavor: Google' \
        http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token |
        python3 -c 'import json, sys; print(json.load(sys.stdin)["access_token"])'
}

# nombre de objeto codificado para la URL de Cloud Storage
codificar() { python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$1"; }
