#!/bin/sh
# Run on a laptop, not the server: preprocessing needs far more memory than
# serving. Needs curl, docker and osmium (apt install osmium-tool).
#
#   OSRM_IMAGE=ghcr.io/project-osrm/osrm-backend:v6.0.0 \
#   BBOX=76.8,28.2,77.8,28.9 \
#   PBF_URLS="https://download.geofabrik.de/asia/india/northern-zone-latest.osm.pbf \
#             https://download.geofabrik.de/asia/india/central-zone-latest.osm.pbf" \
#   scripts/prepare-osrm.sh
#
# Then: rsync -a data/osrm/city.osrm* server:tomato-live/data/osrm/
set -eu
: "${OSRM_IMAGE:?set OSRM_IMAGE (the same tag the server runs)}"
: "${PBF_URLS:?set PBF_URLS to the extracts that cover the city}"
: "${BBOX:?set BBOX to west,south,east,north}"
mkdir -p data/osrm/src
files=""
for url in $PBF_URLS; do
	f="data/osrm/src/$(basename "$url")"
	[ -s "$f" ] || { curl -fL -o "$f.part" "$url" && mv "$f.part" "$f"; }
	files="$files $f"
done
# Cut each extract first, so the merge stays small.
cuts=""
for f in $files; do
	osmium extract --overwrite -b "$BBOX" -o "$f.cut.osm.pbf" "$f"
	cuts="$cuts $f.cut.osm.pbf"
done
osmium merge --overwrite -o data/osrm/city.osm.pbf $cuts
run() { docker run --rm -v "$PWD/data/osrm:/data" "$OSRM_IMAGE" "$@"; }
run osrm-extract -p /opt/car.lua /data/city.osm.pbf
run osrm-partition /data/city.osrm
run osrm-customize /data/city.osrm
