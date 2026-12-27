#!/bin/sh
# Once, on a fresh Ubuntu 24.04 ARM instance, from the project directory:
#   sudo scripts/setup-ec2.sh
set -eu
dir="$(cd "$(dirname "$0")/.." && pwd)"
apt-get update
apt-get install -y docker.io docker-compose-v2 docker-buildx cron make
snap install aws-cli --classic
# Headroom for building the image on a 4 GB machine.
if [ ! -f /swapfile ]; then
	fallocate -l 2G /swapfile && chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
	echo '/swapfile none swap sw 0 0' >> /etc/fstab
fi
# 21:30 UTC is 03:00 in India.
cat > /etc/cron.d/tomato-backup <<CRON
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin
30 21 * * * root $dir/scripts/backup.sh >> /var/log/tomato-backup.log 2>&1
CRON
chmod +x "$dir"/scripts/*.sh
echo "done: now create .env, copy the map to data/osrm and run make up"
