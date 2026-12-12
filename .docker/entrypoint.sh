#!/bin/bash
set -euo pipefail

export DB_FILE="${DB_FILE:-/etc/openvpn/data/users.sqlite}"
export CCD_DIR="${CCD_DIR:-/etc/openvpn/ccds}"
export DEFAULT_NETMASK="${DEFAULT_NETMASK:-255.255.255.0}"
export API_PORT="${API_PORT:-8080}"
export API_LISTEN="${API_LISTEN:-127.0.0.1:${API_PORT}}"
CERTS_DIR=/etc/openvpn/certs
VPN_SUBNET="${VPN_SUBNET:-11.11.0.0/24}"

# Tolak start sebelum OpenVPN jalan jika API_KEY kosong/bawaan atau API
# diarahkan ke semua antarmuka (termasuk tun, yang bisa dijangkau router).
/etc/openvpn/auth check

# Sertifikat dibuat sekali di volume, bukan di image: kunci privat tidak
# masuk layer image dan rebuild tidak mengganti CA. CA lama dipindahkan ke
# volume oleh ./manage.sh rebuild (lihat README, "Sertifikat").
ensure_certs() {
    local files=(ca.crt degonet.crt degonet.key dh.pem) present=0 f
    for f in "${files[@]}"; do
        [[ -s "${CERTS_DIR}/${f}" ]] && present=$((present + 1))
    done
    if (( present == ${#files[@]} )); then
        return 0
    fi
    if (( present > 0 )); then
        echo "Sertifikat di ${CERTS_DIR} tidak lengkap (${present}/${#files[@]}); perbaiki manual." >&2
        exit 1
    fi

    echo "PERINGATAN: ${CERTS_DIR} kosong; membuat CA dan sertifikat server BARU." >&2
    echo "Jika server ini sebelumnya punya CA, pakai ./manage.sh rebuild agar CA lama dipindahkan ke volume." >&2
    mkdir -p "${CERTS_DIR}"
    chmod 700 "${CERTS_DIR}"
    (
        cd "${CERTS_DIR}"
        umask 077
        openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days 7300 \
            -keyout ca.key -out ca.crt -subj "/CN=degonet-ovpn-ca" \
            -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign" 2>/dev/null
        openssl req -newkey rsa:2048 -nodes -sha256 -keyout degonet.key -out degonet.csr -subj "/CN=degonet" 2>/dev/null
        printf 'basicConstraints=CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n' > server.ext
        openssl x509 -req -in degonet.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 1825 -sha256 \
            -extfile server.ext -out degonet.crt 2>/dev/null
        rm -f degonet.csr server.ext ca.srl
        echo "Membuat dh.pem (sekali, bisa beberapa menit)..."
        openssl dhparam -out dh.pem 2048 2>/dev/null
        chmod 644 ca.crt degonet.crt dh.pem
    )
    echo "Sertifikat dibuat. Pindahkan ${CERTS_DIR}/ca.key ke penyimpanan offline." >&2
}

# Router tidak boleh membuka koneksi ke layanan di container ini (API, web
# UI) maupun ke router lain atau jaringan docker lewat tunnel. Panel Degonet
# (jaringan docker) tetap bisa membuka koneksi ke router; balasan router
# diterima sebagai ESTABLISHED.
apply_firewall() {
    iptables -N DEGONET_TUN_IN 2>/dev/null || iptables -F DEGONET_TUN_IN
    iptables -A DEGONET_TUN_IN -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
    iptables -A DEGONET_TUN_IN -p icmp --icmp-type echo-request -j ACCEPT
    iptables -A DEGONET_TUN_IN -j DROP
    iptables -C INPUT -i tun+ -j DEGONET_TUN_IN 2>/dev/null || iptables -I INPUT 1 -i tun+ -j DEGONET_TUN_IN

    iptables -N DEGONET_TUN_FWD 2>/dev/null || iptables -F DEGONET_TUN_FWD
    iptables -A DEGONET_TUN_FWD -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
    iptables -A DEGONET_TUN_FWD -j DROP
    iptables -C FORWARD -i tun+ -j DEGONET_TUN_FWD 2>/dev/null || iptables -I FORWARD 1 -i tun+ -j DEGONET_TUN_FWD

    iptables -t nat -C POSTROUTING -s 10.10.0.0/24 -d "${VPN_SUBNET}" -j MASQUERADE 2>/dev/null ||
        iptables -t nat -A POSTROUTING -s 10.10.0.0/24 -d "${VPN_SUBNET}" -j MASQUERADE
}

ensure_certs
apply_firewall

cleanup() {
    kill "$API_PID" 2>/dev/null || true
    kill "$OVPN_PID" 2>/dev/null || true
}
trap cleanup SIGTERM SIGINT

/etc/openvpn/auth serve &
API_PID=$!

openvpn --config /etc/openvpn/server.conf &
OVPN_PID=$!

wait -n $API_PID $OVPN_PID
cleanup
exit 1
