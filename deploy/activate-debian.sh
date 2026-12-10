#!/usr/bin/env bash
set -euo pipefail

stage=$1
release=$2
[[ $release =~ ^[a-zA-Z0-9._-]+$ && $release != . && $release != .. ]]
target=/opt/kkk-share/releases/$release
previous=$(readlink /opt/kkk-share/current || true)
[[ ! -e $target ]]
install -d -m 755 "$target"
install -m 755 "$stage/kkk-share" "$target/"
cp -a "$stage/web" "$target/web"
runuser -u kkkshare-db -- env MIGRATE_ONLY=1 'DATABASE_URL=postgres:///kkkshare?host=/run/kkk-share-db&port=19093' "$target/kkk-share"
runuser -u kkkshare-db -- psql -X -h /run/kkk-share-db -p 19093 -d kkkshare -v ON_ERROR_STOP=1 <<'SQL'
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO kkkshare_web;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO kkkshare_web;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO kkkshare_web;
SQL

install -m 644 "$stage/kkk-share.service" /etc/systemd/system/kkk-share.service
systemctl daemon-reload
ln -sfn "$target" /opt/kkk-share/current.next
mv -Tf /opt/kkk-share/current.next /opt/kkk-share/current
systemctl enable kkk-share
systemctl restart kkk-share
for attempt in $(seq 1 36); do
    if curl --silent --fail --max-time 4 -H 'Host: share.kkkservers.tech' http://127.0.0.1:19091/healthz >/dev/null; then
        install -m 644 "$stage/nginx-https.conf" /etc/nginx/sites-available/kkk-share-https
        ln -sfn /etc/nginx/sites-available/kkk-share-https /etc/nginx/sites-enabled/kkk-share-https
        nginx -t
        systemctl reload nginx
        exit 0
    fi
    sleep 3
done
if [[ -n $previous ]]; then
    ln -sfn "$previous" /opt/kkk-share/current.next
    mv -Tf /opt/kkk-share/current.next /opt/kkk-share/current
    systemctl restart kkk-share
else
    systemctl stop kkk-share
fi
exit 1
