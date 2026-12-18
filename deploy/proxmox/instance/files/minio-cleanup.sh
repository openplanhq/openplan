#!/bin/sh
# A deleted preview's bucket, with what's in it, its user and its policy.
# Each kind is listed first, so a rerun skips what's gone. An error from
# MinIO fails the Job, where it can be seen: read as "already gone", it would
# leave the data behind, and nothing retries a PostDelete hook that succeeded.
set -eu
mc=$WORK/mc
export MC_CONFIG_DIR=$WORK/.mc
export MC_HOST_root="http://${MINIO_USER}:${MINIO_PASSWORD}@${MINIO_ENDPOINT#http://}"
name="openplan-$INSTANCE"
buckets=$("$mc" ls --json root/)
users=$("$mc" admin user list --json root)
policies=$("$mc" admin policy list --json root)
# A whole JSON field, so openplan-pr1 never matches openplan-pr10.
listed() { printf '%s\n' "$1" | grep -qF "\"$2\":\"$3\""; }
if listed "$buckets" key "$name/"; then "$mc" rb --force "root/$name"; fi
if listed "$users" accessKey "$name"; then "$mc" admin user rm root "$name"; fi
if listed "$policies" policy "$name"; then "$mc" admin policy rm root "$name"; fi
