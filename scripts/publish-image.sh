#!/bin/sh
# OPTIONAL, runs on the image runner (not on the PVE node).
# Publishes a finished image directory into the repository atomically, so that
# vmctl (which does not verify checksums) can trust everything it can see.
#
#   publish-image.sh <staging_dir> <image_name> <version>
#
# <staging_dir> must contain the qcow2, SHA256SUMS and manifest.json and must be
# on the same filesystem as the repository (e.g. $IMAGES_ROOT/.staging/xyz),
# otherwise the final rename is not atomic.
set -eu

staging=${1:?staging dir}; name=${2:?image name}; ver=${3:?version}
root=${IMAGES_ROOT:-/srv/images}
dest="$root/$name/$ver"

[ -d "$staging" ] || { echo "no such staging dir: $staging" >&2; exit 1; }
[ ! -e "$dest" ]  || { echo "already published: $dest" >&2; exit 1; }

( cd "$staging" && sha256sum -c SHA256SUMS )     # verify once, here

mkdir -p "$root/$name"
mv "$staging" "$dest"                            # atomic rename into place
ln -sfn "$ver" "$root/$name/.latest.tmp"
mv -T "$root/$name/.latest.tmp" "$root/$name/latest"   # flip latest last
echo "published $name@$ver"
