# Full-disk encryption (LUKS) — reinstall runbook

Prague's disk is not encrypted today: anyone holding the laptop can read
`/home`, the SSH keys and the sops age key from a USB stick. This runbook
reinstalls it on LUKS2 and restores everything from the restic backup. It
takes about an hour at the laptop, on mains power, on a network you trust.

Once done, a passphrase is asked at every boot (GRUB menu, then the
initrd). Swap is already encrypted with a random key each boot
(`hosts/prague.nix`), so nothing else changes.

## Layout

Today: MBR (`dos`) disk, BIOS boot, GRUB in the MBR gap, one btrfs
partition (`/`, `/nix`, `/home` subvolumes, `/boot` inside it) and swap.
GRUB can't open LUKS2 with Argon2, so `/boot` moves to its own small
unencrypted partition (it only holds kernels and initrds, all from the
public Nix store).

| Partition   | Size  | Contents                               |
| ----------- | ----- | -------------------------------------- |
| `nvme0n1p1` | 1 GiB | ext4 `/boot` (unencrypted)             |
| `nvme0n1p2` | rest  | LUKS2 → btrfs `root`, `nix`, `home`    |
| `nvme0n1p3` | 16 G  | swap (random key every boot, as today) |

## 0. Before you start (do not skip)

The restic password and the B2 keys are sops secrets, and sops is
decrypted by keys that are on the disk you are about to wipe. Get these
out of the laptop first, into Bitwarden (as secure notes):

1. The operator's age key: `~/.config/sops/age/keys.txt`.
2. The restic password and B2 environment:
   `sops -d secrets/restic.yaml` (run in the repo).
3. The host SSH key, in case the restore of `/etc/ssh` fails:
   `sudo cat /etc/ssh/ssh_host_ed25519_key`.

Then confirm the backup is current and restorable:

```sh
sudo systemctl start restic-backup.service   # waits for it to finish
journalctl -u restic-backup -n 30 | grep -E 'snapshot .* saved|restore verified'
```

Both lines must be there (the run restores a probe file byte for byte).
Pause Syncthing on the phone so it does not see an empty laptop folder as
deletions.

## 1. Partition and encrypt (from the NixOS installer USB)

```sh
sudo -i
parted /dev/nvme0n1 -- mklabel msdos
parted /dev/nvme0n1 -- mkpart primary ext4 1MiB 1GiB
parted /dev/nvme0n1 -- set 1 boot on
parted /dev/nvme0n1 -- mkpart primary 1GiB -16GiB
parted /dev/nvme0n1 -- mkpart primary linux-swap -16GiB 100%

mkfs.ext4 -L boot /dev/nvme0n1p1
cryptsetup luksFormat --type luks2 --pbkdf argon2id /dev/nvme0n1p2   # the boot passphrase
cryptsetup open /dev/nvme0n1p2 cryptroot
mkfs.btrfs -L prague /dev/mapper/cryptroot

mount /dev/mapper/cryptroot /mnt
btrfs subvolume create /mnt/root
btrfs subvolume create /mnt/nix
btrfs subvolume create /mnt/home
umount /mnt
mount -o subvol=root,compress=zstd /dev/mapper/cryptroot /mnt
mkdir -p /mnt/{nix,home,boot}
mount -o subvol=nix,compress=zstd,noatime /dev/mapper/cryptroot /mnt/nix
mount -o subvol=home,compress=zstd /dev/mapper/cryptroot /mnt/home
mount /dev/nvme0n1p1 /mnt/boot
```

Use a long passphrase (a diceware phrase of 6+ words). Optionally add a
recovery passphrase to a second key slot and keep it in Bitwarden:
`cryptsetup luksAddKey /dev/nvme0n1p2`.

## 2. Restore the host key and home

```sh
nix-shell -p restic
export RESTIC_REPOSITORY=b2:ivali-prague-restic:prague
export RESTIC_PASSWORD='…'          # from Bitwarden (step 0)
export B2_ACCOUNT_ID='…' B2_ACCOUNT_KEY='…'
restic snapshots --latest 1
restic restore latest --target /mnt --include /etc/ssh --include /home/ivali --include /var/lib/deployment
```

Restoring `/etc/ssh` brings back the host key, which is a sops recipient
(`.sops.yaml`, `prague_host`): the first boot decrypts every secret
without any other key.

## 3. Hardware configuration

```sh
nixos-generate-config --root /mnt --show-hardware-config > /tmp/hw.nix
```

Copy into `hosts/prague/hardware-configuration.nix` (in the restored repo,
`/mnt/home/ivali/prague-infrastructure`) the new UUIDs and the LUKS device:

```nix
boot.initrd.luks.devices.cryptroot.device = "/dev/disk/by-uuid/<uuid of nvme0n1p2>";
fileSystems."/boot" = { device = "/dev/disk/by-uuid/<uuid of nvme0n1p1>"; fsType = "ext4"; };
# "/", "/nix", "/home": device = "/dev/mapper/cryptroot" with their subvol= options
```

Swap: update the PARTUUID in `hosts/prague.nix` (`swapDevices`) to
`nvme0n1p3`'s (`lsblk -no PARTUUID /dev/nvme0n1p3`). `scripts/validate-hardware.sh`
checks the UUIDs before every deploy.

## 4. Install

```sh
cd /mnt/home/ivali/prague-infrastructure
nixos-install --flake .#prague --no-root-passwd
reboot
```

GRUB asks for the passphrase, then the system boots as before. Check:

- `lsblk -f` shows `crypto_LUKS` on `nvme0n1p2` and `swap` on a `dm` device;
- `ls /run/secrets` lists the secrets (the host key decrypted them);
- the app, Tailscale, Syncthing and the reconciler are up:
  `ivali doctor`, `systemctl --failed`.

Commit the hardware changes (`ivali flow quick "LUKS: new disk layout"`),
then unpause Syncthing on the phone.

## If it goes wrong

- Forgotten passphrase: the data is gone; reinstall and restore again
  from restic (which is why step 0 keeps the restic credentials off the
  laptop).
- Secrets missing after boot: restore `/etc/ssh/ssh_host_ed25519_key`
  from Bitwarden, or decrypt with the operator key:
  `SOPS_AGE_KEY_FILE=… sudo nixos-rebuild switch --flake .#prague`.
