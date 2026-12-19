#!/bin/sh
# Removes what a check left in the VM after NIGHTAGENT_VM_KEEP=1 or an
# interruption: the service, its user, mounts under /opt/nightagent and files.
set -eu
. .plan/app-logs/gates/vm/lib.sh
host_setup
guest <<'GUEST'
vm_cleanup
GUEST
