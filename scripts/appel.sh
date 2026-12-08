#!/bin/sh
set -eu

if [ "$#" -ne 0 ]; then
    printf '%s\n' 'Fournir une enveloppe JSON sur stdin.' >&2
    exit 2
fi
: "${KIAO_CHANNEL_SOCKET:?Le profil M3 doit fournir le socket privé de cette exécution}"

exec curl --disable --silent --show-error --fail-with-body --max-time 16 \
    --noproxy '*' --proto '=http' --unix-socket "$KIAO_CHANNEL_SOCKET" \
    --json @- http://localhost/delegate/http
