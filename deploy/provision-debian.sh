#!/usr/bin/env bash
set -euo pipefail

src=$1
for account in kkk-share kkkshare-db; do
    if ! id "$account" >/dev/null 2>&1; then
        useradd --system --user-group --no-create-home --shell /usr/sbin/nologin "$account"
    fi
done
install -d -m 755 /opt/kkk-share/releases /etc/kkk-share
install -d -m 700 -o kkkshare-db -g kkkshare-db /var/lib/kkk-share-db
pg_bin=$(pg_config --bindir)
test -x "$pg_bin/postgres"
ln -sfn "$pg_bin" /opt/kkk-share/postgres-bin
if [[ ! -s /var/lib/kkk-share-db/data/PG_VERSION ]]; then
    runuser -u kkkshare-db -- "$pg_bin/initdb" -D /var/lib/kkk-share-db/data --locale=C.UTF-8 --auth-local=peer --auth-host=scram-sha-256
fi
install -m 644 "$src/clamd-native.conf" /etc/kkk-share/clamd.conf
for unit in kkk-share-db kkk-share-redis kkk-share-clam; do
    install -m 644 "$src/$unit.service" "/etc/systemd/system/$unit.service"
done
systemctl daemon-reload
systemctl enable --now kkk-share-db kkk-share-redis kkk-share-clam

if [[ ! -s /etc/kkk-share/service.env ]]; then
    umask 077
    app_password=$(openssl rand -hex 32)
    share_secret=$(openssl rand -hex 32)
    runuser -u kkkshare-db -- psql -X -h /run/kkk-share-db -p 19093 -d postgres -v ON_ERROR_STOP=1 <<SQL
SELECT format('CREATE ROLE kkkshare_web LOGIN PASSWORD %L', '${app_password}')
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname='kkkshare_web')\gexec
ALTER ROLE kkkshare_web WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD '${app_password}';
SELECT 'CREATE DATABASE kkkshare' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname='kkkshare')\gexec
REVOKE ALL ON DATABASE kkkshare FROM PUBLIC;
GRANT CONNECT ON DATABASE kkkshare TO kkkshare_web;
SQL
    cat > /etc/kkk-share/service.env.new <<ENV
DATABASE_URL=postgres://kkkshare_web:${app_password}@127.0.0.1:19093/kkkshare?sslmode=disable
REDIS_URL=unix:///run/kkk-share-redis/redis.sock?db=0
SHARE_SECRET=${share_secret}
PUBLIC_ORIGIN=https://share.kkkservers.tech
LISTEN=127.0.0.1:19091
TRUSTED_PROXY_IP=127.0.0.1
WEB_DIR=/opt/kkk-share/current/web
STORAGE=/var/lib/kkk-share
CLAMD_ADDR=127.0.0.1:19094
MAX_SCANS=1
MAX_UPLOADS=6
MAX_DOWNLOADS=16
GOMAXPROCS=1
GOMEMLIMIT=200MiB
ENV
    mv /etc/kkk-share/service.env.new /etc/kkk-share/service.env
    umask 022
fi

install -d -m 755 /etc/letsencrypt/renewal-hooks/deploy
cat > /etc/letsencrypt/renewal-hooks/deploy/reload-kkk-share-nginx <<'HOOK'
#!/bin/sh
case " ${RENEWED_DOMAINS:-} " in
    *" share.kkkservers.tech "*) nginx -t && systemctl reload nginx ;;
esac
HOOK
chmod 755 /etc/letsencrypt/renewal-hooks/deploy/reload-kkk-share-nginx
