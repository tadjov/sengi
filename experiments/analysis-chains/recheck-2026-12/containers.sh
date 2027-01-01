#!/usr/bin/env bash
# Throwaway engines at the image digests docker-compose.yml pins.
# Usage: containers.sh up [pg|tiger|pdb|es]... | down | versions
set -euo pipefail

PG_IMAGE=pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782
TIGER_IMAGE=timescale/timescaledb-ha:pg18.7-ts2.32.1-r606.1@sha256:ff4362ab6890052930ef75a72d94b7072fcc510bc79c84722700c1b2b68f3474
PDB_IMAGE=paradedb/paradedb:0.26.8-pg18@sha256:97a698fdf5dbd1748052f60eaf19befb716fe6313c990d91b365715e3d6532d9
ES_IMAGE=docker.elastic.co/elasticsearch/elasticsearch:9.5.5@sha256:13b4a40bb095774f5fda635e45fd5677cc6a26565e42b24997b0c72b88e75984

wait_pg() {
  until docker exec "$1" pg_isready -U postgres -q 2>/dev/null; do sleep 1; done
  # The entrypoint restarts the server once after init; wait for the final one to accept queries.
  sleep 3
  until docker exec "$1" psql -U postgres -tAc 'select 1' >/dev/null 2>&1; do sleep 1; done
}

up() {
  case "$1" in
    pg) docker run -d --rm --name rc-pg -e POSTGRES_PASSWORD=x -p 55901:5432 "$PG_IMAGE" >/dev/null && wait_pg rc-pg ;;
    tiger) docker run -d --rm --name rc-tiger -e POSTGRES_PASSWORD=x -p 55902:5432 "$TIGER_IMAGE" >/dev/null && wait_pg rc-tiger ;;
    pdb) docker run -d --rm --name rc-pdb -e POSTGRES_PASSWORD=x -p 55903:5432 "$PDB_IMAGE" >/dev/null && wait_pg rc-pdb ;;
    es)
      docker run -d --rm --name rc-es -e discovery.type=single-node -e xpack.security.enabled=false \
        -e ES_JAVA_OPTS="-Xms1g -Xmx1g" -p 55904:9200 "$ES_IMAGE" >/dev/null
      until curl -sf localhost:55904/_cluster/health >/dev/null; do sleep 2; done
      ;;
    *) echo "unknown engine $1" >&2; exit 2 ;;
  esac
  echo "rc-$1 up"
}

versions() {
  for c in rc-pg rc-tiger rc-pdb; do
    printf '%s\t%s\t' "$c" "$(docker inspect -f '{{.Config.Image}} {{.Image}}' "$c")"
    docker exec "$c" psql -U postgres -tAc "select version()"
    docker exec "$c" psql -U postgres -tAc \
      "select name || ' ' || default_version from pg_available_extensions where name in ('pg_search', 'pg_textsearch', 'vector') order by 1"
  done
  printf 'rc-es\t%s\n' "$(docker inspect -f '{{.Config.Image}} {{.Image}}' rc-es)"
  curl -s localhost:55904/ | grep -E '"number"|lucene_version'
}

case "${1:-}" in
  up) shift; for engine in "$@"; do up "$engine"; done ;;
  down) docker rm -f rc-pg rc-tiger rc-pdb rc-es 2>/dev/null || true ;;
  versions) versions ;;
  *) echo "usage: $0 up [pg|tiger|pdb|es]... | down | versions" >&2; exit 2 ;;
esac
