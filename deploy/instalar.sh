#!/usr/bin/env bash
# Instala o actualiza contabb en un servidor Ubuntu con nginx.
# Uso (como root, desde la carpeta con el ejecutable y estos archivos):
#   sudo ./instalar.sh dominio1 [dominio2 ...]
# Es idempotente: la primera vez crea la base, el usuario del sistema y el
# sitio; las siguientes solo reemplazan el ejecutable y reinician.
set -euo pipefail
cd "$(dirname "$0")"
[ $# -ge 1 ] || { echo "uso: sudo $0 dominio [dominio...]" >&2; exit 2; }

if ! command -v psql >/dev/null; then
    apt-get update -qq
    apt-get install -y -qq postgresql >/dev/null
fi
systemctl enable --now postgresql >/dev/null

id contabb >/dev/null 2>&1 || useradd --system --home /opt/contabb --shell /usr/sbin/nologin contabb
install -d -o root -g root -m 755 /opt/contabb
install -d -o root -g contabb -m 750 /etc/contabb

if [ ! -f /etc/contabb/contabb.env ]; then
    pw=$(openssl rand -hex 24)
    sudo -u postgres psql -qc "CREATE ROLE contabb LOGIN PASSWORD '$pw'"
    sudo -u postgres createdb -O contabb contabb
    umask 027
    cat > /etc/contabb/contabb.env <<ENV
CONTABB_DATABASE_URL=postgres://contabb:$pw@127.0.0.1:5432/contabb?sslmode=disable
CONTABB_ADDR=127.0.0.1:8090
CONTABB_HTTPS=1
ENV
    chgrp contabb /etc/contabb/contabb.env
fi

# rol de la aplicación: sin permisos de dueño, la seguridad por filas aplica
if ! grep -q '^CONTABB_APP_DATABASE_URL=' /etc/contabb/contabb.env; then
    apw=$(openssl rand -hex 24)
    sudo -u postgres psql -qc "DO \$\$ BEGIN
        IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'contabb_app') THEN CREATE ROLE contabb_app LOGIN PASSWORD '$apw';
        ELSE ALTER ROLE contabb_app LOGIN PASSWORD '$apw'; END IF; END \$\$"
    echo "CONTABB_APP_DATABASE_URL=postgres://contabb_app:$apw@127.0.0.1:5432/contabb?sslmode=disable" >> /etc/contabb/contabb.env
fi
# rol de las consultas de la IA: sin login, solo lectura (los permisos los da contabb al arrancar)
sudo -u postgres psql -qc "DO \$\$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'contabb_ia') THEN CREATE ROLE contabb_ia NOLOGIN; END IF; END \$\$"
sudo -u postgres psql -qc "GRANT contabb_ia TO contabb_app"
# el dueño ejecuta migraciones y comandos de administración sobre todas las licencias
sudo -u postgres psql -qc "ALTER ROLE contabb BYPASSRLS"
grep -q '^CONTABB_DOMINIO=' /etc/contabb/contabb.env || echo "CONTABB_DOMINIO=$1" >> /etc/contabb/contabb.env
# clave maestra de las credenciales de facturación: si se pierde, hay que volver a ingresarlas
grep -q '^CONTABB_CLAVE_MAESTRA=' /etc/contabb/contabb.env || echo "CONTABB_CLAVE_MAESTRA=$(openssl rand -base64 32)" >> /etc/contabb/contabb.env

# respaldo antes de reemplazar el ejecutable (aplica migraciones al arrancar)
install -d -o root -g root -m 700 /var/backups/contabb
(umask 077; sudo -u postgres pg_dump -Fc contabb > "/var/backups/contabb/contabb-$(date +%Y%m%d-%H%M%S).dump")
ls -1t /var/backups/contabb/*.dump | tail -n +11 | xargs -r rm --

# respaldos diarios a Cloud Storage, prueba mensual de restauración y estado
# para Cloud Monitoring, cuando /etc/contabb/respaldos.env indica el bucket
if [ -d respaldos ] && [ -f /etc/contabb/respaldos.env ]; then
    install -d -o root -g root -m 755 /opt/contabb/respaldos
    install -o root -g root -m 755 respaldos/*.sh /opt/contabb/respaldos/
    install -o root -g root -m 644 respaldos/*.service respaldos/*.timer /etc/systemd/system/
    systemctl daemon-reload
    systemctl enable --now contabb-respaldo.timer contabb-prueba-restauracion.timer contabb-estado.timer >/dev/null
fi

install -o root -g root -m 755 contabb /opt/contabb/contabb.new
mv /opt/contabb/contabb.new /opt/contabb/contabb
install -o root -g root -m 644 contabb.service /etc/systemd/system/contabb.service
systemctl daemon-reload
systemctl enable contabb >/dev/null
systemctl restart contabb

site=/etc/nginx/sites-available/contabb
if [ ! -f "$site" ]; then
    sed "s/DOMINIOS/$*/" nginx-contabb.conf > "$site"
    ln -s "$site" /etc/nginx/sites-enabled/contabb
    nginx -t
    systemctl reload nginx
    args=()
    for d in "$@"; do args+=(-d "$d"); done
    certbot --nginx --non-interactive --redirect "${args[@]}"
fi

sleep 1
systemctl is-active contabb
curl -fsS -o /dev/null -w "contabb responde: %{http_code}\n" http://127.0.0.1:8090/login
