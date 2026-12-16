#!/bin/sh
# First boot of the openplan server (Lightsail's Ubuntu 24.04): swap, Docker
# and Compose. Terraform then copies openplan's files over SSH and starts it,
# once /var/lib/openplan-bootstrap/done says this has finished.
#
# Lightsail runs this once, as root, when the instance is created, and can't
# change it afterwards. ../main.tf ignores later edits to it rather than
# replace the server, and its data, to apply them; ../deploy.tf runs it again
# over SSH on a server whose first boot didn't finish, so it must be safe to
# run twice.
#
# POSIX sh, not bash: Lightsail puts its own launch script in front of this
# one and runs the two as one /bin/sh script, so the line above is never
# read. Ubuntu's sh is dash, which refused `set -o pipefail` and stopped here.
set -eux

# 2 GiB of swap. The server has 2 GiB of memory, and a run's providers can
# briefly want more than openplan's services leave.
if ! swapon --show=NAME --noheadings | grep -qx /swapfile; then
  fallocate -l 2G /swapfile
  chmod 600 /swapfile
  mkswap /swapfile
  swapon /swapfile
fi
grep -q '^/swapfile ' /etc/fstab || echo '/swapfile none swap sw 0 0' >> /etc/fstab
echo 'vm.swappiness = 10' > /etc/sysctl.d/90-openplan.conf
sysctl --system

# Container logs rotate, so months of them can't fill the disk.
mkdir -p /etc/docker
cat > /etc/docker/daemon.json <<'EOF'
{"log-driver": "json-file", "log-opts": {"max-size": "10m", "max-file": "3"}}
EOF

# unattended-upgrades often holds the package lock on a first boot.
export DEBIAN_FRONTEND=noninteractive
apt-get -o DPkg::Lock::Timeout=600 update
apt-get -o DPkg::Lock::Timeout=600 install -y docker.io docker-compose-v2
systemctl enable --now docker

install -d -m 0755 /opt/openplan /var/lib/openplan-bootstrap
touch /var/lib/openplan-bootstrap/done
