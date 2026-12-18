#!/bin/sh
# The executor load test's runsc wrapper (#586). EXECUTOR_SANDBOX_RUNSC points
# here only for the test; every call goes on to the real runsc unchanged.
#
# The executor deletes a sandbox after `runsc wait`, while the sandbox's
# cgroup and its bundle's config.json still exist. On that delete this reads
# what the sandbox used, from the cgroup, and which run and activity it
# belonged to, from config.json, and writes one line to the executor's own
# stdout (PID 1's), where `kubectl logs` and `docker logs` pick it up:
#
#   sandbox-usage {"sandbox":"…","run":"run_…","activity":"plan",
#     "memory_peak_bytes":…,"cpu_usage_usec":…,"oom_kill":0,"at":"…"}
#
# The executor deletes each sandbox twice (once more on its way out, in case
# create failed halfway); the second finds no cgroup and writes nothing.
# Nothing here may change what runsc does: a failed read only loses the line.

real=${LOADTEST_REAL_RUNSC:-/usr/local/bin/runsc}
cgroupfs=${LOADTEST_CGROUP_FS:-/sys/fs/cgroup}

usage() {
	root= subcommand= sandbox=
	while [ $# -gt 0 ]; do
		case $1 in
		--root) root=$2; shift ;;
		--root=*) root=${1#--root=} ;;
		delete) subcommand=delete ;;
		esac
		sandbox=$1
		shift
	done
	[ "$subcommand" = delete ] && [ -n "$root" ] || return 0

	# --root is <sandbox state>/runsc, and the bundle sits beside it.
	config=$(cat "${root%/runsc}/bundles/$sandbox/config.json" 2>/dev/null) || return 0
	cgroup=$cgroupfs$(field cgroupsPath)
	[ -d "$cgroup" ] || return 0

	peak=$(cat "$cgroup/memory.peak")
	cpu=$(awk '$1 == "usage_usec" { print $2 }' "$cgroup/cpu.stat")
	oom=$(awk '$1 == "oom_kill" { print $2 }' "$cgroup/memory.events")
	# Every run activity mounts something under <run root>/<tenant>/<run>/:
	# the workspace, or for upload-log only the run's logs.
	run=$(printf '%s' "$config" | grep -o '/run_[0-9a-f]*/' | head -n 1 | tr -d /)
	# The sandbox's command is `openplan-executor activity <name>`.
	activity=$(printf '%s' "$config" | grep -o '"activity","[^"]*"' | cut -d'"' -f4)

	printf 'sandbox-usage {"sandbox":"%s","run":"%s","activity":"%s","memory_peak_bytes":%s,"cpu_usage_usec":%s,"oom_kill":%s,"at":"%s"}\n' \
		"$sandbox" "$run" "$activity" "${peak:-null}" "${cpu:-null}" "${oom:-null}" \
		"$(date -u +%Y-%m-%dT%H:%M:%SZ)" >/proc/1/fd/1
}

# config.json is one line of JSON; this reads one string field from it.
field() {
	printf '%s' "$config" | grep -o "\"$1\":\"[^\"]*\"" | head -n 1 | cut -d'"' -f4
}

usage "$@" 2>/dev/null
exec "$real" "$@"
