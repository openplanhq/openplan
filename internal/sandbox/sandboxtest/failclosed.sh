#!/bin/sh
# The executor refuses to start when it cannot start sandboxes, or cannot hold
# every run's workspace, before it dials Temporal.
set -eu
image="$1"
if output=$(docker run --rm -e TEMPORAL_ADDRESS=unused:7233 -e VALKEY_URL=redis://unused:6379/0 \
    --cap-drop ALL --cap-add SETUID --cap-add SETGID --cap-add CHOWN \
    --security-opt no-new-privileges:true "$image" 2>&1); then
  echo "FAIL: the executor started without SYS_ADMIN"; exit 1
fi
case "$output" in
  *"sandbox:"*) echo "ok: refuses to start without what runsc needs" ;;
  *) echo "FAIL: want \"sandbox:\" in: $output"; exit 1 ;;
esac

# Every privilege, but more sessions' workspaces than memory to hold them: a
# workspace is a tmpfs, so they would run the executor out of memory before
# any run met its quota (#505). 1048576 MiB is a TiB, more than any runner.
if output=$(docker run --rm -e TEMPORAL_ADDRESS=unused:7233 -e VALKEY_URL=redis://unused:6379/0 -e EXECUTOR_WORKSPACE_MIB=1048576 \
    --cap-drop ALL --cap-add SYS_ADMIN --cap-add SETUID --cap-add SETGID --cap-add SETFCAP --cap-add CHOWN \
    --cap-add NET_ADMIN --cap-add NET_RAW --sysctl net.ipv4.ip_forward=1 \
    --security-opt no-new-privileges:true --security-opt seccomp=unconfined --security-opt apparmor=unconfined \
    --cgroupns private --tmpfs /var/lib/openplan/runs "$image" 2>&1); then
  echo "FAIL: the executor started with workspaces its memory can't hold"; exit 1
fi
case "$output" in
  *"EXECUTOR_WORKSPACE_MIB"*) echo "ok: refuses workspaces its memory can't hold" ;;
  *) echo "FAIL: want \"EXECUTOR_WORKSPACE_MIB\" in: $output"; exit 1 ;;
esac
