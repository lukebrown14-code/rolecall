#!/usr/bin/env bash
# Only for a disposable native Ubuntu Actions runner. Never install packages on the host.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted ]] || exit 2
dir=$(mktemp -d "${RUNNER_TEMP:?}/rolecall-arch.XXXXXXXX")
root=$dir/root
mkdir "$root"
fetch() { curl --fail --location --retry 3 --output "$2" "$1"; }
case $(uname -m) in
    x86_64)
        fetch https://archive.archlinux.org/iso/2027.01.01/archlinux-bootstrap-x86_64.tar.zst "$dir/image"
        echo "6f1a49a4032e737ef5b48e7b111a12046d5599f8069844b8caf4cbf573985297  $dir/image" | sha256sum -c -
        sudo tar --numeric-owner --strip-components=1 -xf "$dir/image" -C "$root"
        mirror='https://geo.mirror.pkgbuild.com/$repo/os/$arch'
        keyring=archlinux
        ;;
    aarch64)
        # Verify the upstream signature against the Arch Linux ARM release key before unpacking.
        key=68B3537F39A313B3E574D06777193F152BDBE6A6
        url=http://os.archlinuxarm.org/os/ArchLinuxARM-aarch64-latest.tar.gz
        fetch "$url.sig" "$dir/image.sig"
        fetch "$url" "$dir/image"
        fetch "https://keyserver.ubuntu.com/pks/lookup?op=get&search=0x$key" "$dir/public.asc"
        export GNUPGHOME="$dir/gnupg"
        mkdir -m 700 "$GNUPGHOME"
        gpg --batch --import "$dir/public.asc"
        gpg --batch --export "$key" > "$dir/trusted.gpg"
        gpgv --keyring "$dir/trusted.gpg" "$dir/image.sig" "$dir/image"
        sudo tar --numeric-owner -xf "$dir/image" -C "$root"
        mirror='http://mirror.archlinuxarm.org/$arch/$repo'
        keyring=archlinuxarm
        ;;
    *) exit 2 ;;
esac

printf 'Server = %s\n' "$mirror" | sudo tee "$root/etc/pacman.d/mirrorlist"
sudo cp --remove-destination -L /etc/resolv.conf "$root/etc/resolv.conf"
sudo mkdir "$root/work"
git archive HEAD | sudo tar -x -C "$root/work"

# Ubuntu restricts user namespaces. Allow only this installed browser, as on the Debian job.
sed "s|/opt/rolecall/rolecall-desktop|/usr/lib/rolecall/rolecall-desktop|" \
    packaging/linux/deb/rolecall > "$dir/profile"
sudo apparmor_parser -a "$dir/profile"
trap 'sudo apparmor_parser -R "$dir/profile"' EXIT
# Private mounts go away when the last process in this namespace exits.
sudo unshare --mount --propagation private --pid --fork --kill-child bash -euo pipefail -s -- "$root" "$keyring" "$GITHUB_RUN_NUMBER" <<'HOST'
root=$1
# Pacman needs a mount for / and Chromium needs a real namespace root.
mount --bind "$root" "$root"
mount --rbind /dev "$root/dev"
mount -t proc proc "$root/proc"
mount --rbind /sys "$root/sys"
mount -t tmpfs tmpfs "$root/run"
cd "$root"
mkdir .old-root
pivot_root . .old-root
cd /
umount -l /.old-root
rmdir /.old-root
exec /usr/bin/env -i PATH=/usr/local/bin:/usr/bin HOME=/root LANG=C.UTF-8 \
    PREVIEW_NUMBER="$3" bash -euo pipefail -s -- "$2" <<'ARCH'
pacman-key --init
pacman-key --populate "$1"
pacman -Sy --needed --noconfirm "$1-keyring"
pacman -Su --needed --noconfirm base base-devel
cd /work
bash scripts/test-arch-packages.sh
ARCH
HOST
sudo cp -r "$root/work/tester" .
sudo chown -R "$(id -u):$(id -g)" tester
(cd tester && sha256sum -c checksums.txt)
cat tester/README.txt >> "$GITHUB_STEP_SUMMARY"
