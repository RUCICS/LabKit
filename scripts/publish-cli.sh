#!/usr/bin/env bash
# Mirror a CLI release from GitHub onto a LabKit server, so the install
# scripts (/api/cli/install.sh, /api/cli/install.ps1) can download it without
# reaching GitHub. Uploads every archive and checksums.txt of the release,
# then points /api/cli/latest at it.
#
#   LABKIT_SERVER_URL=https://lab.example LABKIT_ADMIN_TOKEN=... scripts/publish-cli.sh v1.0.0
#
# Needs gh (authenticated) and curl. Set LABKIT_CLI_ASSETS to a directory that
# already holds the release files to skip the GitHub download, e.g. when the
# server cannot reach GitHub and the files were copied over by hand.
set -euo pipefail

version=${1:?usage: publish-cli.sh <version, e.g. v1.0.0>}
server=${LABKIT_SERVER_URL:?set LABKIT_SERVER_URL}
token=${LABKIT_ADMIN_TOKEN:?set LABKIT_ADMIN_TOKEN}
repo=${LABKIT_CLI_REPO:-RUCICS/LabKit}

if [[ -n "${LABKIT_CLI_ASSETS:-}" ]]; then
  dir=$LABKIT_CLI_ASSETS
else
  dir=$(mktemp -d)
  trap 'rm -rf "$dir"' EXIT
  gh release download "$version" --repo "$repo" --dir "$dir" \
    --pattern "labkit_${version}_*" --pattern checksums.txt
fi

# PUT a body to an admin path. curl -f lets redirects through as success
# (a plain-http server URL answers 308 and the upload never happens), so
# anything but 2xx fails here.
put() {
  local code
  code=$(curl -sS -o /dev/null -w '%{http_code}' -X PUT -H "Authorization: Bearer $token" "$@")
  [[ $code == 2?? ]] || { echo "PUT ${*: -1} answered $code" >&2; exit 1; }
}

[[ -f "$dir/checksums.txt" ]] || { echo "no checksums.txt in $dir" >&2; exit 1; }
# Upload exactly what checksums.txt lists, and check each file against it.
while read -r sum name; do
  [[ -f "$dir/$name" ]] || { echo "checksums.txt lists $name but it is missing" >&2; exit 1; }
  got=$(sha256sum "$dir/$name" 2>/dev/null || shasum -a 256 "$dir/$name")
  [[ "${got%% *}" == "$sum" ]] || { echo "$name does not match checksums.txt" >&2; exit 1; }
  put --upload-file "$dir/$name" "$server/api/admin/cli/dist/$version/$name"
  echo "uploaded $name"
done < "$dir/checksums.txt"
put --upload-file "$dir/checksums.txt" "$server/api/admin/cli/dist/$version/checksums.txt"
put --data-binary "$version" "$server/api/admin/cli/latest"
echo "$server/api/cli/latest now serves $version"
