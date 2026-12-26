#!/bin/sh
# Run off the server. Put a city extract at data/osrm/city.osm.pbf first.
set -eu
: "${OSRM_IMAGE:?set OSRM_IMAGE}"
run() { docker run --rm -v "$PWD/data/osrm:/data" "$OSRM_IMAGE" "$@"; }
run osrm-extract -p /opt/car.lua /data/city.osm.pbf
run osrm-partition /data/city.osrm
run osrm-customize /data/city.osrm
