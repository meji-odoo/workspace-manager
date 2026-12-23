#!/usr/bin/env bash
set -euo pipefail
version="${1:?version required}"
binary="${2:?binary required}"
output="${3:?output path required}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([~+.-][a-zA-Z0-9.+~-]+)?$ ]]
arch="$(dpkg --print-architecture)"
stage="$(mktemp -d)"
package=""
cleanup() {
  rm -rf -- "$stage"
  if [[ -n "$package" ]]; then rm -f -- "$package"; fi
}
trap cleanup EXIT
chmod 0755 "$stage"
package="$(mktemp -- "${output}.XXXXXX")"
install -d -m 0755 "$stage/DEBIAN"
install -Dm0755 "$binary" "$stage/usr/bin/odoo-workspace-manager"
install -Dm0644 packaging/odoo-workspace-manager.desktop "$stage/usr/share/applications/odoo-workspace-manager.desktop"
install -Dm0644 packaging/odoo-workspace-manager.svg "$stage/usr/share/icons/hicolor/scalable/apps/odoo-workspace-manager.svg"
install -Dm0644 packaging/odoo-workspace-manager.png "$stage/usr/share/icons/hicolor/256x256/apps/odoo-workspace-manager.png"
cat > "$stage/DEBIAN/control" <<CONTROL
Package: odoo-workspace-manager
Version: $version
Architecture: $arch
Maintainer: Odoo Workspace Manager contributors
Section: devel
Priority: optional
Depends: libc6 (>= 2.34), libgtk-3-0t64, libwebkit2gtk-4.1-0, git, postgresql-client, xdg-utils
Recommends: gh, bubblewrap, pkexec, libnotify-bin
Description: Manage isolated Odoo development workspaces
 Manage linked Git worktrees, Odoo processes, PostgreSQL databases, and
 interactive terminals from a local desktop application.
CONTROL
chmod 0644 "$stage/DEBIAN/control"
dpkg-deb -Zxz -z3 --root-owner-group --build "$stage" "$package"
chmod 0644 "$package"
mv -f -- "$package" "$output"
