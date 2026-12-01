#!/bin/sh
# Samples the cgroups of the pods a load test step depends on, every 2 s,
# until killed (step.sh starts and stops it). One CSV line per pod per tick:
#
#   at,target,memory_current,usage_usec,nr_periods,nr_throttled,throttled_usec,oom_kill
#
# Each read is the container's own cgroup (its /sys/fs/cgroup), so the
# executor's includes every sandbox nested under it. Floci, Postgres and
# Temporal are sampled too: when they throttle, plans slow down without the
# executor being the cause, and the summary shows which.
set -u
ns=${NS:-openplan}

read_target() {
	kubectl -n "$ns" exec "$1" ${2:+-c "$2"} -- \
		cat /sys/fs/cgroup/memory.current /sys/fs/cgroup/cpu.stat /sys/fs/cgroup/memory.events 2>/dev/null |
		awk -v at="$(date -u +%Y-%m-%dT%H:%M:%SZ)" -v target="$3" '
			NR == 1 { mem = $1 }
			$1 == "usage_usec" || $1 == "nr_periods" || $1 == "nr_throttled" || $1 == "throttled_usec" || $1 == "oom_kill" { v[$1] = $2 }
			END { if (mem != "") printf "%s,%s,%s,%s,%s,%s,%s,%s\n", at, target, mem, v["usage_usec"], v["nr_periods"], v["nr_throttled"], v["throttled_usec"], v["oom_kill"] }'
}

echo "at,target,memory_current,usage_usec,nr_periods,nr_throttled,throttled_usec,oom_kill"
while :; do
	# In the background, so one slow exec doesn't stretch the others' ticks.
	read_target deploy/openplan-executor executor executor &
	read_target deploy/floci "" floci &
	read_target deploy/postgres "" postgres &
	read_target deploy/temporal "" temporal &
	sleep 2
	wait
done
