#!/usr/bin/env bash
set -euo pipefail
report=${1:?Usage: check-release-scan.sh GRYPE_JSON}
jq -e '(.matches|type=="array") and .distro.name=="ubuntu" and .distro.version=="24.04" and (.descriptor.db.status.valid == true)' "$report" >/dev/null
blocked=$(jq -r '
  .matches[]
  | select(.artifact.type=="deb" and (.vulnerability.severity|IN("High","Critical")) and .vulnerability.fix.state=="fixed")
  | [.artifact.name, .artifact.version, .vulnerability.id, (.vulnerability.fix.versions | join(","))]
  | @tsv' "$report")
if [[ -n "$blocked" ]]; then
  printf 'Fixable High/Critical Ubuntu package findings:\n%s\n' "$blocked" >&2
  exit 1
fi
echo 'No fixable High/Critical Ubuntu package matches.'
