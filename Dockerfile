FROM node:24-alpine AS frontend
WORKDIR /src
COPY web/package*.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS backend
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN mkdir -p /image/var/lib/kkk-share && chmod 700 /image/var/lib/kkk-share \
    && touch /image/var/lib/kkk-share/.keep \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /kkk-share .

# The application is static. Include the cert bundle for optional TLS connections.
FROM scratch
COPY --from=backend /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=backend --chown=11001:11001 /image/var/lib/ /var/lib/
COPY --from=backend /kkk-share /usr/local/bin/kkk-share
COPY --from=frontend /src/dist /srv/www
USER 11001:11001
ENV WEB_DIR=/srv/www STORAGE=/var/lib/kkk-share LISTEN=:9000
ENTRYPOINT ["/usr/local/bin/kkk-share"]
