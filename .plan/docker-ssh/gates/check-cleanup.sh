#!/bin/sh
# Passes when Docker holds only the images listed in BEFORE (one image ID per
# line, as `docker images -a -q --no-trunc` prints them before the work), no
# container, network or volume whose name starts with nightagent-e2e, and an
# empty build cache.
#
#   sh .plan/docker-ssh/gates/check-cleanup.sh BEFORE
set -eu
before=${1:?usage: check-cleanup.sh FILE-WITH-IMAGE-IDS-FROM-BEFORE}
now=$(docker images -a -q --no-trunc | sort -u)
extra=$(printf '%s\n' "$now" | grep -vxF -f "$before" || :)
if [ -n "$extra" ]; then
	echo "images that were not there before:" >&2
	printf '%s\n' "$extra" >&2
	exit 1
fi
leftovers=$(
	docker ps -a -q --filter name=nightagent-e2e
	docker network ls -q --filter name=nightagent-e2e
	docker volume ls -q --filter name=nightagent-e2e
)
if [ -n "$leftovers" ]; then
	echo "e2e containers, networks or volumes are left: $leftovers" >&2
	exit 1
fi
cache=$(docker builder du 2>/dev/null | sed -n 's/^Total:[[:space:]]*//p')
case $cache in '' | 0 | 0B) ;; *)
	echo "the build cache holds $cache" >&2
	exit 1
	;;
esac
echo "only the earlier images remain and the build cache is empty"
