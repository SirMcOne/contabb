#!/usr/bin/env bash
# Compila contabb para Linux y lo instala en la VM de GCP.
# Uso: deploy/desplegar.sh dominio [dominio...]
set -euo pipefail
cd "$(dirname "$0")/.."
VM=${CONTABB_VM:-libroreclamo-vm}
ZONA=${CONTABB_ZONA:-us-central1-a}

mkdir -p bin/linux
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/linux/contabb ./cmd/contabb
rm -rf bin/linux/respaldos
cp -r deploy/instalar.sh deploy/contabb.service deploy/nginx-contabb.conf deploy/respaldos bin/linux/
gcloud compute ssh "$VM" --zone "$ZONA" --quiet --command "rm -rf ~/contabb-deploy && mkdir -p ~/contabb-deploy"
gcloud compute scp --zone "$ZONA" --quiet --recurse bin/linux/* "$VM":contabb-deploy/
gcloud compute ssh "$VM" --zone "$ZONA" --quiet --command "chmod +x ~/contabb-deploy/instalar.sh && sudo ~/contabb-deploy/instalar.sh $*"
