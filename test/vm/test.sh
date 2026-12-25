#!/usr/bin/env bash
# End-to-end test with real arrays inside the VM started by start.sh.
# Usage: test.sh <work-dir>   (needs a fresh VM and a built ./uraid)
set -euo pipefail
work=$(realpath "$1"); root=$(cd "$(dirname "$0")/../.." && pwd)
opts=(-i "$work/key" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=3)
vm() { ssh "${opts[@]}" -p 2222 root@127.0.0.1 "$@"; }

scp -q "${opts[@]}" -P 2222 "$root/uraid" root@127.0.0.1:/usr/local/bin/uraid
vm 'cat > /root/inside.sh' < "$root/test/vm/inside.sh"
vm bash /root/inside.sh before-reboot
old=$(vm cat /proc/sys/kernel/random/boot_id)
vm systemctl reboot || true
for _ in $(seq 45); do
  new=$(vm cat /proc/sys/kernel/random/boot_id 2>/dev/null || true)
  [ -n "$new" ] && [ "$new" != "$old" ] && break
  sleep 1
done
[ -n "$new" ] && [ "$new" != "$old" ] || { echo "FAIL: VM did not come back"; exit 1; }
vm bash /root/inside.sh after-reboot
echo "ALL VM TESTS PASSED"
