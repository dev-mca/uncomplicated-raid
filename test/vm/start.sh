#!/usr/bin/env bash
# Starts a throwaway Debian VM with five empty 1-2 GB test disks (sda..sde).
# Usage: start.sh <work-dir> <debian-cloud-image.qcow2>
# QEMU runs inside a podman container; no real disk of the host is passed in.
set -euo pipefail
work=$(realpath "$1"); image=$(realpath "$2"); here=$(cd "$(dirname "$0")" && pwd)

podman image exists uraid-vm || podman build -t uraid-vm "$here"
[ -f "$work/key" ] || ssh-keygen -q -t ed25519 -N '' -f "$work/key"
mkdir -p "$work/seed"
printf 'instance-id: uraid-test\nlocal-hostname: uraid-test\n' > "$work/seed/meta-data"
cat > "$work/seed/user-data" <<C
#cloud-config
users:
  - name: root
    ssh_authorized_keys: ["$(cat "$work/key.pub")"]
disable_root: false
package_update: true
packages: [mdadm]
C
cp --reflink=auto "$image" "$work/root.qcow2"

podman run -d --rm --name uraid-vm --device /dev/kvm -p 127.0.0.1:2222:2222 \
  -v "$work:/vm:z" uraid-vm bash -ec '
  cd /vm
  qemu-img resize -q root.qcow2 8G
  xorriso -as mkisofs -quiet -V cidata -J -r -o seed.iso seed
  disks=()
  i=0
  for size in 1G 1G 1G 2G 512M; do
    i=$((i+1)); rm -f "disk$i.raw"; truncate -s "$size" "disk$i.raw"
    disks+=(-drive "file=disk$i.raw,format=raw,if=none,id=d$i"
            -device "scsi-hd,drive=d$i,bus=scsi0.0,scsi-id=$i,serial=TESTDISK$i")
  done
  exec qemu-system-x86_64 -enable-kvm -cpu host -smp 2 -m 1536 -display none \
    -serial file:console.log -device virtio-scsi-pci,id=scsi0 \
    -drive file=root.qcow2,if=none,id=root -device virtio-blk-pci,drive=root,bootindex=0 \
    -drive file=seed.iso,if=virtio,format=raw,readonly=on \
    -nic user,model=virtio-net-pci,hostfwd=tcp::2222-:22 "${disks[@]}"'
echo "VM started. Stop it with: podman stop uraid-vm"
