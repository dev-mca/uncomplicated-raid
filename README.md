# uraid – Uncomplicated RAID

[![test](https://github.com/dev-mca/uncomplicated-raid/actions/workflows/test.yml/badge.svg)](https://github.com/dev-mca/uncomplicated-raid/actions/workflows/test.yml)

Software RAID 1 for Linux without the mdadm homework. Inspired by ufw, the
Uncomplicated Firewall. Not affiliated with Unraid.

```
sudo uraid create sdb sdc /data     # mirror two empty disks, mounted for good
uraid status                        # is everything fine?
sudo uraid replace sdb sdd          # swap a disk
sudo uraid alerts you@example.com   # mail when a disk fails
```

`uraid` is a thin layer over `mdadm`. The result is a normal Linux RAID that
keeps working without `uraid`.

> **Early version.** Tested on Debian 13 in a virtual machine, not yet on real
> hardware. Have a backup. RAID does not replace one.

## What it does for you

`create` builds the mirror, formats it with ext4, adds it to `mdadm.conf` and
`/etc/fstab`, updates the initramfs and mounts it. `replace` keeps a working old
disk in the mirror until the new one is complete.

## How it protects your data

- It only uses whole disks that are unused and carry no known filesystem,
  partition table, RAID or LVM signature. There is no `--force`.
- It shows size, model and serial number and asks you to type a word.
- It checks the disks again after you confirmed.
- `--dry-run` lists every step without changing anything.
- It refuses to replace the disk that holds the only complete copy.
- Changed files in `/etc` get a copy ending in `.uraid-backup`.
- `/etc/fstab` gets `nofail`, so a broken RAID does not stop the server booting.

It cannot recognise raw data without any signature. Check the serial numbers.

## Install

Needs Linux and `mdadm` (`sudo apt install mdadm`). Build with Go 1.27 or later:

```
git clone https://github.com/dev-mca/uncomplicated-raid.git
cd uncomplicated-raid
CGO_ENABLED=0 go build -o uraid .
sudo install uraid /usr/local/bin/
```

## Reusing an old disk

`uraid` refuses disks that contain something. If you are certain that you do not
need the content, unmount the disk and erase its signatures yourself, partitions
first. **This makes the data on it inaccessible:**

```
sudo wipefs -a /dev/sdX1    # each partition
sudo wipefs -a /dev/sdX     # then the disk
```

## Limits

- Only two-disk RAID 1 on extra disks, not for the disk the system runs from.
- `alerts` needs a working `sendmail` command, for example from `msmtp-mta`.
- `status` exits with 0 if all is well, 2 if a RAID needs attention, 1 on errors.

## Tests

`go test ./...` uses a fake machine. The end-to-end test builds real arrays in a
throwaway VM (needs podman, KVM and a Debian 13 `genericcloud` qcow2 image):

```
mkdir /tmp/uraid-vm
test/vm/start.sh /tmp/uraid-vm debian-13-genericcloud-amd64.qcow2
test/vm/test.sh /tmp/uraid-vm      # once the VM has finished booting
podman stop uraid-vm
```

## License

[MIT](LICENSE)
