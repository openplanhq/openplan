#!/bin/sh
# A deleted preview's bucket, with what's in it, its user and its policy.
set -eu
mc=$WORK/mc
export MC_CONFIG_DIR=$WORK/.mc
export MC_HOST_root="http://${MINIO_USER}:${MINIO_PASSWORD}@${MINIO_ENDPOINT#http://}"
name="openplan-$INSTANCE"
if "$mc" ls "root/$name" >/dev/null 2>&1; then "$mc" rb --force "root/$name"; fi
if "$mc" admin user info root "$name" >/dev/null 2>&1; then "$mc" admin user rm root "$name"; fi
if "$mc" admin policy info root "$name" >/dev/null 2>&1; then "$mc" admin policy rm root "$name"; fi
