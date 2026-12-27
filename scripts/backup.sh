#!/bin/sh
# Nightly from cron (see scripts/setup-ec2.sh).
set -eu
cd "$(dirname "$0")/.."
BACKUP_BUCKET="${BACKUP_BUCKET:-$(sed -n 's/^BACKUP_BUCKET=//p' .env)}"
: "${BACKUP_BUCKET:?set BACKUP_BUCKET in .env}"
f="$(mktemp)"
trap 'rm -f "$f"' EXIT
docker compose exec -T postgres pg_dump -U tomato -Fc tomato > "$f"
# Do not upload a dump that cannot be read back.
docker compose exec -T postgres pg_restore -l < "$f" > /dev/null
aws s3 cp "$f" "s3://$BACKUP_BUCKET/tomato-$(date +%F).dump"
echo "$(date -Is) backed up to s3://$BACKUP_BUCKET"
