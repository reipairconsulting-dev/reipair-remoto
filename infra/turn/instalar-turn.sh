#!/usr/bin/env bash
# ReiPair Remoto: instala e endurece o coturn numa VM Ubuntu da Oracle Cloud (secao 2.3.65.24).
# Idempotente: pode rodar de novo. Le /etc/reipair-turn/instalar.env (DOMINIO, EMAIL_LE) e, opcionalmente,
# a variavel de ambiente REMOTO_TURN_SECRET. NUNCA imprime o segredo.
set -euo pipefail

ENV_ARQ=/etc/reipair-turn/instalar.env
if [ -r "$ENV_ARQ" ]; then . "$ENV_ARQ"; fi
: "${DOMINIO:?defina DOMINIO em $ENV_ARQ (ex.: turn.reipair.com.br)}"
: "${EMAIL_LE:?defina EMAIL_LE em $ENV_ARQ (aviso de vencimento do Lets Encrypt)}"
REALM="${REALM:-$DOMINIO}"
PORTA_RELAY_MIN="${PORTA_RELAY_MIN:-49152}"
PORTA_RELAY_MAX="${PORTA_RELAY_MAX:-49999}"
# Limites pensados para a VM micro Always Free (50 Mbps). Unidade do coturn: BYTES por segundo.
BPS_TOTAL="${BPS_TOTAL:-5000000}"      # ~40 Mbps somados, com folga dentro dos 50 Mbps
BPS_SESSAO="${BPS_SESSAO:-1000000}"    # ~8 Mbps por alocacao
QUOTA_USUARIO="${QUOTA_USUARIO:-4}"    # alocacoes simultaneas por credencial
QUOTA_TOTAL="${QUOTA_TOTAL:-100}"
RETENCAO_LOG_DIAS="${RETENCAO_LOG_DIAS:-7}"
export DEBIAN_FRONTEND=noninteractive

[ "$(id -u)" -eq 0 ] || { echo "rode como root (sudo)"; exit 1; }

echo "[1/8] pacotes"
apt-get update -y
apt-get install -y coturn certbot iptables-persistent netfilter-persistent unattended-upgrades curl

echo "[2/8] swap de 1 GB (a micro tem 1 GB de RAM)"
if ! swapon --show | grep -q .; then
  fallocate -l 1G /swapfile && chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
  grep -q '^/swapfile' /etc/fstab || echo '/swapfile none swap sw 0 0' >> /etc/fstab
fi

echo "[3/8] atualizacao automatica de seguranca"
cat > /etc/apt/apt.conf.d/52reipair-turn <<'APT'
Unattended-Upgrade::Automatic-Reboot "true";
Unattended-Upgrade::Automatic-Reboot-Time "06:30";
Unattended-Upgrade::Remove-Unused-Dependencies "true";
APT
cat > /etc/apt/apt.conf.d/20auto-upgrades <<'APT'
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
APT
systemctl enable --now unattended-upgrades

echo "[4/8] segredo da credencial temporaria"
install -d -m 750 -o root -g turnserver /etc/reipair-turn
SEGREDO_ARQ=/etc/reipair-turn/segredo
if [ -n "${REMOTO_TURN_SECRET:-}" ]; then
  (umask 077; printf '%s' "$REMOTO_TURN_SECRET" > "$SEGREDO_ARQ")
elif [ ! -s "$SEGREDO_ARQ" ]; then
  (umask 077; head -c 48 /dev/urandom | base64 -w0 | tr -d '=+/' | head -c 64 > "$SEGREDO_ARQ")
fi
[ "$(wc -c < "$SEGREDO_ARQ")" -ge 32 ] || { echo "segredo com menos de 32 caracteres"; exit 1; }
chown root:turnserver "$SEGREDO_ARQ"; chmod 640 "$SEGREDO_ARQ"

echo "[5/8] configuracao do coturn"
IP_PUBLICO="$(curl -4 -fsS --max-time 10 https://api.ipify.org || true)"
IP_PRIVADO="$(hostname -I | awk '{print $1}')"
TEM_CERT=0
if [ -r "/etc/letsencrypt/live/${DOMINIO}/fullchain.pem" ]; then TEM_CERT=1; fi

install -d -m 750 -o root -g turnserver /etc/coturn/certs
install -d -m 750 -o turnserver -g turnserver /var/log/coturn
SEGREDO="$(cat "$SEGREDO_ARQ")"
CONF=/etc/coturn/turnserver.conf
{
  echo "# Gerado por instalar-turn.sh (ReiPair Remoto). Nao edite a mao: rode o script de novo."
  echo "listening-port=3478"
  if [ "$TEM_CERT" = 1 ]; then
    echo "tls-listening-port=5349"
    echo "cert=/etc/coturn/certs/fullchain.pem"
    echo "pkey=/etc/coturn/certs/privkey.pem"
  else
    echo "no-tls"
  fi
  echo "no-dtls"
  if [ -n "$IP_PUBLICO" ]; then echo "external-ip=${IP_PUBLICO}/${IP_PRIVADO}"; fi
  cat <<CONF
realm=${REALM}
server-name=${DOMINIO}
fingerprint
lt-cred-mech
use-auth-secret
static-auth-secret=${SEGREDO}
# STUN Binding anonimo recusado
secure-stun
stale-nonce=600
# Relay: so UDP, faixa pequena, sem multicast, sem redes privadas nem metadata da Oracle (169.254.169.254)
no-tcp-relay
no-multicast-peers
min-port=${PORTA_RELAY_MIN}
max-port=${PORTA_RELAY_MAX}
denied-peer-ip=0.0.0.0-0.255.255.255
denied-peer-ip=10.0.0.0-10.255.255.255
denied-peer-ip=100.64.0.0-100.127.255.255
denied-peer-ip=127.0.0.0-127.255.255.255
denied-peer-ip=169.254.0.0-169.254.255.255
denied-peer-ip=172.16.0.0-172.31.255.255
denied-peer-ip=192.0.0.0-192.0.0.255
denied-peer-ip=192.0.2.0-192.0.2.255
denied-peer-ip=192.168.0.0-192.168.255.255
denied-peer-ip=198.18.0.0-198.19.255.255
denied-peer-ip=198.51.100.0-198.51.100.255
denied-peer-ip=203.0.113.0-203.0.113.255
denied-peer-ip=240.0.0.0-255.255.255.255
denied-peer-ip=::1
denied-peer-ip=fc00::-fdff:ffff:ffff:ffff:ffff:ffff:ffff:ffff
denied-peer-ip=fe80::-febf:ffff:ffff:ffff:ffff:ffff:ffff:ffff
# Limites (bytes por segundo e alocacoes)
bps-capacity=${BPS_TOTAL}
max-bps=${BPS_SESSAO}
user-quota=${QUOTA_USUARIO}
total-quota=${QUOTA_TOTAL}
# Log em arquivo proprio (sem verbose), rotacionado por logrotate
log-file=/var/log/coturn/turn.log
simple-log
no-stdout-log
CONF
} > "$CONF"
chown root:turnserver "$CONF"; chmod 640 "$CONF"
if [ -f /etc/default/coturn ]; then sed -i 's/^#\?TURNSERVER_ENABLED=.*/TURNSERVER_ENABLED=1/' /etc/default/coturn; fi

cat > /etc/logrotate.d/reipair-turn <<LOGR
/var/log/coturn/turn.log {
  daily
  rotate ${RETENCAO_LOG_DIAS}
  compress
  missingok
  notifempty
  create 640 turnserver turnserver
  postrotate
    systemctl kill -s HUP coturn.service >/dev/null 2>&1 || true
  endscript
}
LOGR

echo "[6/8] firewall do sistema (a imagem Ubuntu da Oracle ja traz regras iptables proprias)"
abre() { iptables -C INPUT "$@" 2>/dev/null || iptables -I INPUT 1 "$@"; }
abre -p tcp --dport 80   -j ACCEPT        # so para o desafio HTTP-01 do Lets Encrypt
abre -p udp --dport 3478 -j ACCEPT
abre -p tcp --dport 3478 -j ACCEPT
abre -p tcp --dport 5349 -j ACCEPT
abre -p udp --dport "${PORTA_RELAY_MIN}:${PORTA_RELAY_MAX}" -j ACCEPT
# Defesa em profundidade: o usuario do coturn nao fala com redes privadas nem com o metadata
for rede in 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 169.254.0.0/16 100.64.0.0/10 127.0.0.0/8; do
  iptables -C OUTPUT -m owner --uid-owner turnserver -d "$rede" -j REJECT 2>/dev/null \
    || iptables -I OUTPUT 1 -m owner --uid-owner turnserver -d "$rede" -j REJECT
done
netfilter-persistent save

echo "[7/8] certificado Lets Encrypt (HTTP-01, porta 80)"
install -d /etc/letsencrypt/renewal-hooks/deploy
cat > /etc/letsencrypt/renewal-hooks/deploy/reipair-turn.sh <<HOOK
#!/bin/sh
install -m 640 -o root -g turnserver /etc/letsencrypt/live/${DOMINIO}/fullchain.pem /etc/coturn/certs/fullchain.pem
install -m 640 -o root -g turnserver /etc/letsencrypt/live/${DOMINIO}/privkey.pem   /etc/coturn/certs/privkey.pem
systemctl restart coturn
HOOK
chmod 755 /etc/letsencrypt/renewal-hooks/deploy/reipair-turn.sh
if [ "$TEM_CERT" = 0 ]; then
  if certbot certonly --standalone -d "$DOMINIO" -m "$EMAIL_LE" --agree-tos --no-eff-email -n; then
    /etc/letsencrypt/renewal-hooks/deploy/reipair-turn.sh || true
    echo "Certificado emitido. Rodando o instalador de novo para ligar o TLS."
    exec "$0"
  else
    echo "AVISO: certificado nao emitido (o DNS de $DOMINIO ja aponta para esta VM? a porta 80 esta liberada na Oracle?)."
    echo "O coturn sobe so em 3478, sem TLS. Corrija e rode: sudo /usr/local/sbin/instalar-turn.sh"
  fi
fi

echo "[8/8] subir o coturn"
systemctl enable coturn
systemctl restart coturn
sleep 2
if systemctl is-active --quiet coturn; then echo "coturn ativo"; else journalctl -u coturn -n 30 --no-pager; exit 1; fi
echo "Pronto. O segredo esta em $SEGREDO_ARQ (so root e grupo turnserver). Grave-o como REMOTO_TURN_SECRET nas Edge Functions."
