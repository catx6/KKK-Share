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
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /kkk-share .

FROM alpine:3.25
RUN addgroup -S -g 11001 share && adduser -S -D -H -u 11001 -G share share \
    && install -d -o 11001 -g 11001 -m 700 /var/lib/kkk-share
COPY --from=backend /kkk-share /usr/local/bin/kkk-share
COPY --from=frontend /src/dist /srv/www
USER 11001:11001
ENV WEB_DIR=/srv/www STORAGE=/var/lib/kkk-share LISTEN=:9000
ENTRYPOINT ["/usr/local/bin/kkk-share"]
