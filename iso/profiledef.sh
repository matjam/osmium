#!/usr/bin/env bash
# shellcheck disable=SC2034
# archiso profile for the Osmium installer ISO (UEFI only).

iso_name="osmium"
iso_label="OSMIUM_$(date --date="@${SOURCE_DATE_EPOCH:-$(date +%s)}" +%Y%m)"
iso_publisher="Osmium"
iso_application="Osmium installer"
iso_version="$(date --date="@${SOURCE_DATE_EPOCH:-$(date +%s)}" +%Y.%m.%d)"
install_dir="arch"
bootmodes=('uefi.systemd-boot')
pacman_conf="pacman.conf"
airootfs_image_type="squashfs"
airootfs_image_tool_options=('-comp' 'zstd' '-Xcompression-level' '15' '-b' '1M')
bootstrap_tarball_compression=('zstd' '-c' '-T0' '--long' '-19')
file_permissions=(
  ["/etc/shadow"]="0:0:400"
  ["/root"]="0:0:750"
  ["/usr/local/bin/osmium-install"]="0:0:755"
  ["/usr/local/bin/osmium-autoinstall"]="0:0:755"
  ["/usr/local/bin/osmium-console"]="0:0:755"
)
