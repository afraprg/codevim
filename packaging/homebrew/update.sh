#!/bin/sh
# Points a copy of the Homebrew formula at a published version.
#
#   packaging/homebrew/update.sh 0.1.0 path/to/homebrew-tap/Formula/codevim.rb
#
# The tag must already be on GitHub: the checksum is taken from its source
# archive. The release workflow runs this; codevim.rb here keeps a placeholder
# checksum, so it can't be installed before it has been updated.
set -eu

if [ $# -ne 2 ]; then
	echo "usage: $0 VERSION FORMULA" >&2
	exit 2
fi
version=${1#v}
formula=$2
here=$(cd "$(dirname "$0")" && pwd)
url=https://github.com/afraprg/codevim/archive/refs/tags/v$version.tar.gz

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --retry 5 --retry-all-errors -o "$tmp/source.tar.gz" "$url"
sum=$( (shasum -a 256 "$tmp/source.tar.gz" 2>/dev/null || sha256sum "$tmp/source.tar.gz") | cut -d' ' -f1)

sed -e "s|^  url \".*\"|  url \"$url\"|" \
	-e "s|^  sha256 \".*\"|  sha256 \"$sum\"|" \
	"$here/codevim.rb" > "$tmp/codevim.rb"
mkdir -p "$(dirname "$formula")"
cp "$tmp/codevim.rb" "$formula"
echo "$formula: $version $sum"
