# This checkout's executor over the published image, which already carries
# runsc, OpenTofu and the guest root: Dockerfile.executor downloads those, and
# a build in a cloud session has no network. stack.sh builds the binary on the
# host and this copies it to both places Dockerfile.executor puts it.
FROM ghcr.io/openplanhq/openplan-executor:latest
COPY openplan-executor /usr/local/bin/openplan-executor
COPY openplan-executor /opt/openplan/guest/usr/local/bin/openplan-executor
