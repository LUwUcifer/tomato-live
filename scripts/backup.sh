#!/bin/sh
# Nightly from cron, in the project directory.
set -eu
: "${BACKUP_BUCKET:?set BACKUP_BUCKET}"
f="$(mktemp)"
trap 'rm -f "$f"' EXIT
docker compose exec -T postgres pg_dump -U tomato -Fc tomato > "$f"
aws s3 cp "$f" "s3://$BACKUP_BUCKET/tomato-$(date +%F).dump"
