# DegoNet OpenVPN Server Configuration

## Setup

Generate certificate authority (local, non-Docker runs only; the Docker image creates certificates on first start, see [Certificates](#certificates)):

```bash
bash setup-certs.sh
```

Build authentication binary (the web UI is embedded, so build it first):

```bash
cd auth-src/web
npm ci && npm run build
cd ..
CGO_ENABLED=0 go build -ldflags="-s -w" -o auth .
cd ..
```

Skipping the web build still compiles; `/` then just says the UI is not built.

## CLI Usage

Manage users via the auth binary:

```bash
./auth add <username> <ip> <password> [netmask]
./auth list
./auth delete <username>
```

Example:

```bash
./auth add budi 10.8.0.10 rahasia 255.255.255.0
./auth list
./auth delete budi
```

Notes for the `add` command:

- Username and IP must be unique in the database.
- Password is required (at least 8 characters). There is no longer a default password equal to the username.
- Successful output is shown in table format and the password value is masked as `****`.

## Web UI

`auth serve` also serves a web dashboard at `/` (with Docker: `http://<server>:8080/`, port set by `API_HOST_PORT`). Log in with `API_KEY`; the browser gets a 12-hour `HttpOnly` session cookie.

- List, search and filter users by online/offline status
- Add (next free IP in `VPN_SUBNET` is suggested), edit IP/netmask/password, delete and bulk delete
- Live status from the OpenVPN management interface: public IP, connected time, traffic, and kick

The frontend is Preact + Vite in `auth-src/web`. For development, run `./auth serve` (port 8080) and then:

```bash
cd auth-src/web
npm run dev
```

Vite proxies `/api` to `http://localhost:8080` (override with `API_TARGET`).

## HTTP API

Start API server:

```bash
API_KEY=<random key> ./auth serve                                   # 127.0.0.1:8080
API_KEY=<random key> API_LISTEN=127.0.0.1:8080,100.64.1.2:8080 ./auth serve
./auth check                                                        # validate API_KEY and API_LISTEN, then exit
```

`serve` refuses to start when `API_KEY` is empty, a known default such as `changeme`, or shorter than 16 characters, and when `API_LISTEN` contains a wildcard address (`0.0.0.0`, `::`, `:80`). Inside the server the tunnel interface is up too, so a wildcard would expose the API to every router.

All endpoints except `/api/login` and `/api/logout` require the `X-API-Key` header (or a web UI session cookie). The public `POST /api/auth` endpoint was removed: routers authenticate only through the OpenVPN auth hook.

### Endpoints

**GET /api/users** — List all users

```bash
curl -H "X-API-Key: your-secret-key" http://localhost/api/users
```

**POST /api/users** — Add user (`password` required, at least 8 characters)

```bash
curl -X POST -H "X-API-Key: your-secret-key" -H "Content-Type: application/json" \
  -d '{"username":"budi","password":"R4hasiaPanjang","ip":"10.8.0.10","netmask":"255.255.255.0"}' \
  http://localhost/api/users
```

**DELETE /api/users/{username}** — Delete user and disconnect its active session (`502` if the user was deleted but the session could not be disconnected)

```bash
curl -X DELETE -H "X-API-Key: your-secret-key" http://localhost/api/users/budi
```

**PUT /api/users/{username}** — Update password, IP and/or netmask (omitted fields stay unchanged). A new password, IP or netmask disconnects the active session so the router logs in again with the new values.

```bash
curl -X PUT -H "X-API-Key: your-secret-key" -H "Content-Type: application/json" \
  -d '{"ip":"10.8.0.11","password":"BaruPanjang1"}' \
  http://localhost/api/users/budi
```

**GET /api/status** — Connected clients from the OpenVPN management interface

```bash
curl -H "X-API-Key: your-secret-key" http://localhost/api/status
```

**POST /api/users/{username}/kick** — Disconnect a connected client

```bash
curl -X POST -H "X-API-Key: your-secret-key" http://localhost/api/users/budi/kick
```

**GET /api/config** — VPN subnet and default netmask (used by the web UI)

### Response Format

```json
{"success": true, "user": {"username": "budi", "ip": "10.8.0.10", "netmask": "255.255.255.0"}}
{"success": false, "error": "username already exists"}
```

## Run

Locally:

```bash
sudo openvpn server.conf
```

Docker:

```bash
docker compose up -d --build
```

Or use the interactive manager, which sets the API secret in `.env`, creates the `degonet-network` network if missing, and wraps the common compose/user actions:

```bash
./manage.sh            # interactive menu
./manage.sh secret     # generate or enter API_KEY, then recreate the container
./manage.sh rebuild    # rebuild image and start
./manage.sh help       # all actions (status, up, restart, logs, health, users, user:add, user:delete, ...)
```

`API_KEY` is read from `.env` in the project root (next to `docker-compose.yml`); without it `docker compose` refuses to start the container, and the container itself refuses `changeme` and other defaults. After changing it the container must be recreated (`./manage.sh up`), a plain restart keeps the old value.

### Network exposure

- The only public port is `1194/TCP`. The API and web UI are published on `API_HOST_BIND:API_HOST_PORT` (default `127.0.0.1:8080`). To reach the web UI over Tailscale, set `API_HOST_BIND` to the host's Tailscale IP; never `0.0.0.0`.
- Inside the container the API listens on `127.0.0.1:80` and `10.10.0.2:80` (the `degonet-network` address used by the Degonet panel), not on the tunnel interface.
- The entrypoint installs iptables rules for `tun+`: routers can only answer connections and ping the server. They cannot open connections to the API, web UI or any service in the container, to other routers, or to the docker network. Connections from the Degonet panel to routers keep working.

```bash
docker exec degonet-openvpn iptables -S DEGONET_TUN_IN
docker exec degonet-openvpn iptables -S DEGONET_TUN_FWD
```

### Certificates

The image no longer contains certificates. On first start the entrypoint creates the CA, server certificate and `dh.pem` in the `openvpn_certs` volume (`/etc/openvpn/certs`); later starts and rebuilds reuse them.

**Upgrading from an image that generated certificates at build time:** use `./manage.sh rebuild` (or `./manage.sh up`) while the old container still exists. It copies `/etc/openvpn/certs` from the old container into the new `openvpn_certs` volume before the new image starts, so the CA stays the same. A plain `docker compose up -d --build` skips this and the new container creates a new CA (routers that do not verify the server certificate, which is the RouterOS default, keep working).

After the first start, move `ca.key` out of the server; OpenVPN only needs `ca.crt`, `degonet.crt`, `degonet.key` and `dh.pem`:

```bash
docker cp degonet-openvpn:/etc/openvpn/certs/ca.key ./ca.key   # store it encrypted in the team password manager
docker exec degonet-openvpn rm /etc/openvpn/certs/ca.key
shred -u ./ca.key
```

Manage users inside container:

```bash
docker exec degonet-openvpn /etc/openvpn/auth add <username> <ip> <password> [netmask]
docker exec degonet-openvpn /etc/openvpn/auth list
docker exec degonet-openvpn /etc/openvpn/auth delete <username> [username...] [-y]
docker exec -it degonet-openvpn /etc/openvpn/auth delete
```

Running `auth delete` without a username opens an interactive checklist: type to search (username or IP), `space`/`tab` to select, `ctrl+a` to select all visible, `enter` to continue, `esc` to cancel. Deleting multiple users asks for confirmation; pass `-y` to skip it.

## Configuration

Environment variables (set via `.env` in `auth-src/` or Docker environment):

| Variable | Default | Description |
|---|---|---|
| `DB_FILE` | `/etc/openvpn/data/users.sqlite` | SQLite database path |
| `CCD_DIR` | `/etc/openvpn/ccds` | Client config directory |
| `DEFAULT_NETMASK` | `255.255.255.0` | Default netmask for new users |
| `API_KEY` | (required for serve) | API key for HTTP API authentication; random, at least 16 characters, not a default value |
| `API_PORT` | `80` | HTTP API server port, used when `API_LISTEN` is not set |
| `API_LISTEN` | `127.0.0.1:$API_PORT` | Comma-separated `host:port` addresses the API listens on; wildcards are rejected (compose: `127.0.0.1:80,10.10.0.2:80`) |
| `API_HOST_BIND` | `127.0.0.1` | Host address the API/web UI is published on (docker compose only) |
| `API_HOST_PORT` | `8080` | Host port the API/web UI is published on (docker compose only) |
| `MGMT_ADDR` | `localhost:7505` | OpenVPN management interface, used for online status and kick |
| `VPN_SUBNET` | `11.11.0.0/24` | VPN subnet, used by the web UI to suggest free IPs |
