#!/bin/sh
set -e

if [ "${WARP_ENABLE:-1}" = "1" ] && command -v wgcf >/dev/null 2>&1 && command -v wireproxy >/dev/null 2>&1; then
  (
    cd /tmp
    if [ ! -f wgcf-profile.conf ]; then
      wgcf register --accept-tos >/dev/null 2>&1 || true
      wgcf generate >/dev/null 2>&1 || true
    fi
    if [ -f wgcf-profile.conf ]; then
      cp wgcf-profile.conf wireproxy.conf
      printf '\n[Socks5]\nBindAddress = 127.0.0.1:40000\n' >> wireproxy.conf
      wireproxy -c /tmp/wireproxy.conf >/dev/null 2>&1 &
      echo "[WARP] wireproxy SOCKS5 ativo em 127.0.0.1:40000"
    fi
  ) || true
fi

exec ./lunarbot
