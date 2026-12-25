#!/usr/bin/env bash
# Runs inside the VM. Never run this on a real machine: it erases disks.
set -euo pipefail
[ "$(hostname)" = uraid-test ] || { echo "refusing: not the test VM"; exit 1; }

ok() { echo "ok    $*"; }
fail() { echo "FAIL  $*"; cat /tmp/out; cat /proc/mdstat; exit 1; }
# expect <exit code> <text in output> <typed answer> <uraid arguments...>
expect() {
  local code=$1 text=$2 answer=$3 got=0; shift 3
  printf '%s\n' "$answer" | uraid "$@" > /tmp/out 2>&1 || got=$?
  [ "$got" = "$code" ] || fail "uraid $*: exit $got, want $code"
  grep -qF -- "$text" /tmp/out || fail "uraid $*: output lacks '$text'"
  ok "uraid $* -> $text"
}
data_intact() { (cd /data && sha256sum --quiet -c /root/sum) || fail "data damaged"; ok "data intact"; }

if [ "$1" = after-reboot ]; then
  timeout 30 bash -c 'until mountpoint -q /data; do sleep 0.5; done' || fail "/data not mounted after reboot"
  ok "mounted after reboot"
  data_intact
  expect 0 "mounted at /data" "" status
  exit
fi

expect 0 "No software RAID found" "" status
expect 1 "refusing to use /dev/vda" erase create vda sda /data
expect 0 "Dry run" "" create sda sdb /data --dry-run
expect 1 "cancelled" no create sda sdb /data
[ -z "$(wipefs -n /dev/sda /dev/sdb)" ] || fail "disks touched without confirmation"
ok "disks untouched so far"

mkfs.ext4 -q /dev/sdb
expect 1 "it contains ext4" erase create sda sdb /data
wipefs -qa /dev/sdb

expect 0 "Done." erase create sda sdb /data
mountpoint -q /data || fail "not mounted"
head -c 100M /dev/urandom > /data/file; (cd /data && sha256sum file > /root/sum)
mdadm --wait /dev/md/data || true
expect 0 "OK  mounted at /data" "" status
expect 1 "part of something else" erase create sda sdb /data2

expect 1 "too small" replace replace sdb sde

echo 20000 > /proc/sys/dev/raid/speed_limit_max   # slow enough to interrupt
echo replace | timeout -s INT 5 uraid replace sdb sdc > /tmp/out 2>&1 && fail "was not interrupted"
expect 1 "busy" replace replace sda sdd
echo 200000 > /proc/sys/dev/raid/speed_limit_max
expect 0 "Continuing" "" replace sdb sdc
grep -q "complete again" /tmp/out || fail "resume did not finish"
data_intact

expect 1 "it contains linux_raid_member" replace replace sda sdb
mdadm /dev/md/data --fail /dev/sda 2>/dev/null
expect 2 "FAILED" "" status
expect 1 "only complete copy" replace replace sdc sdd
expect 0 "complete again" replace replace sda sdd
data_intact

echo 1 > /sys/block/sdc/device/delete   # like pulling the cable
timeout 20 bash -c 'until uraid status | grep -q "1 of 2 disks missing"; do dd if=/dev/zero of=/data/tick bs=4k count=1 conv=fsync status=none; sleep 0.5; done' || fail "loss not noticed"
uraid status > /tmp/out 2>&1 || true; cat /tmp/out
wipefs -qa /dev/sdb
expect 0 "complete again" replace replace missing sdb
data_intact
expect 0 "OK  mounted at /data" "" status

expect 1 "cannot send mail" "" alerts me@example.com
printf '#!/bin/sh\ncat >> /tmp/mail\n' > /usr/sbin/sendmail; chmod +x /usr/sbin/sendmail
expect 0 "test mail" "" alerts me@example.com
grep -q "To: me@example.com" /tmp/mail || fail "no test mail"
ok "test mail handed to sendmail"
sync
