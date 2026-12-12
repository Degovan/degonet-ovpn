FROM node:24-alpine AS web

WORKDIR /web

COPY auth-src/web/package.json auth-src/web/package-lock.json ./
RUN npm ci

COPY auth-src/web/ ./
RUN npm run build

FROM golang:1.25-alpine AS builder

WORKDIR /build

COPY auth-src/go.mod auth-src/go.sum* ./
RUN go mod download

COPY auth-src/ ./
COPY --from=web /web/dist ./web/dist
RUN go mod tidy && CGO_ENABLED=0 go build -ldflags="-s -w" -o auth .

FROM alpine:latest

RUN apk add --no-cache \
    openvpn \
    iptables \
    bash \
    iputils \
    curl \
    openssl

WORKDIR /etc/openvpn

COPY --from=builder /build/auth /etc/openvpn/auth
COPY .docker/entrypoint.sh /etc/openvpn/
COPY server.conf /etc/openvpn/

ENV DB_FILE=/etc/openvpn/data/users.sqlite
ENV DEFAULT_NETMASK=255.255.255.0
ENV CCD_DIR=/etc/openvpn/ccds
ENV API_PORT=80
ENV API_LISTEN=127.0.0.1:80

EXPOSE 1194 80

# Sertifikat TIDAK dibuat di image: kunci privat tidak boleh masuk layer image
# dan rebuild tidak boleh mengganti CA. Entrypoint membuatnya sekali di volume
# /etc/openvpn/certs.
RUN chmod +x /etc/openvpn/auth \
    && chmod +x /etc/openvpn/entrypoint.sh \
    && mkdir -p /etc/openvpn/ccds /etc/openvpn/data /etc/openvpn/certs

CMD ["/etc/openvpn/entrypoint.sh"]
