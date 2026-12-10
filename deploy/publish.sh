#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT

(cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$stage/kkk-share" .)
npm --prefix web run build
cp -R web/dist "$stage/web"
cp deploy/activate-debian.sh deploy/kkk-share.service deploy/nginx-https.conf "$stage/"

server=${SHARE_SSH_SERVER:-root@nl1.kkkservers.tech}
host_key=${SHARE_SSH_HOST_KEY:-13.143.175.91}
ssh_cmd=(ssh -F /dev/null -o "HostKeyAlias=$host_key" -o StrictHostKeyChecking=yes -o BatchMode=yes "$server")
remote_stage=$("${ssh_cmd[@]}" 'mktemp -d /root/kkk-share-release.XXXXXXXX')
[[ $remote_stage =~ ^/root/kkk-share-release\.[a-zA-Z0-9]+$ ]]
release="$(git rev-parse --short HEAD)-$(date -u +%Y%m%d%H%M%S)"
tar -C "$stage" -cf - . | "${ssh_cmd[@]}" "tar -xf - -C '$remote_stage'"
"${ssh_cmd[@]}" "bash '$remote_stage/activate-debian.sh' '$remote_stage' '$release'"
