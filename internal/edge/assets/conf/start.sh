#!/bin/sh
# Container command: reload nginx every 6h (picks up renewed certs), run nginx in foreground.
# A config that fails nginx -t is not reloaded, and says so in `docker logs`
# every 6h instead of silently serving old certificates until they expire.
CONF=/etc/nginx/edge/nginx.conf
(
    while :; do
        sleep 21600
        if out=$(nginx -c "$CONF" -t -q 2>&1); then
            nginx -c "$CONF" -s reload
        else
            echo "edge: $(date -u '+%Y/%m/%d %H:%M:%S') [warn] periodic reload skipped: nginx -t failed — renewed certificates are NOT loaded: $out" >&2
        fi
    done
) &
exec nginx -c "$CONF" -g 'daemon off;'
