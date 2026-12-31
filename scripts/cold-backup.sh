#!/usr/bin/env bash
# Trusted operator tool for quiesced clusters. Requires a dedicated restic repository.
set -euo pipefail
umask 077
: "${RESTIC_REPOSITORY:?set a dedicated restic repository}"
: "${RESTIC_PASSWORD_FILE:?set an absolute repository password file}"
: "${SHOAL_CLUSTER:?set the cluster name}"
[[ "$RESTIC_PASSWORD_FILE" == /* && "$SHOAL_CLUSTER" =~ ^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$ ]] || exit 2
[[ "$RESTIC_REPOSITORY" == /* || "$RESTIC_REPOSITORY" == *:* ]] || exit 2
suite=$(cd "$(dirname "$0")/.." && pwd)
cloud=$suite/bin/shoalstack
archive=$(realpath "${REEF:-$suite/../ReefVirt}/bin/reef-archive")
tag="shoal-cold-$SHOAL_CLUSTER"
use=()
if [[ -n ${SHOAL_ETCD:-} ]];then use=(-etcd "$SHOAL_ETCD" -cluster "$SHOAL_CLUSTER");fi
work=
cleanup(){ if [[ -n $work ]]; then rm -rf -- "$work"; fi; }
trap cleanup EXIT
case "${1:-}" in
 save)
  [[ $# -ge 3 ]] || exit 2
  controller=$(realpath "$2")
  shift 2
  work=$(mktemp -d "${TMPDIR:-/tmp}/shoal-save.XXXXXXXX")
  work=$(realpath "$work")
  mkdir "$work/nodes"
  "$cloud" -state "$controller" "${use[@]}" -registry-export "$work/registry"
  test -s "$controller/admin.token"
  install -m 600 "$controller/admin.token" "$work/admin.token"
  printf '%s\n' "$SHOAL_CLUSTER" > "$work/cluster"
  for node in "$@"; do
   name=$(basename "$node")
   [[ $name =~ ^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$ ]] || exit 2
   "$archive" save "$node" "$work/nodes/$name"
   "$archive" verify "$work/nodes/$name"
  done
  (cd "$work" && restic backup --host "$SHOAL_CLUSTER" --tag "$tag" --json cluster registry admin.token nodes)
  ;;
 restore)
  # Restore into fresh directories. Never start possibly duplicate guests.
  [[ $# == 3 && "$2" =~ ^[0-9a-f]{8,64}$ && ! -e "$3" && ! -L "$3" ]] || exit 2
  parent=$(realpath "$(dirname "$3")")
  work=$(mktemp -d "$parent/.shoal-restore.XXXXXXXX")
  restic restore "$2" --verify --target "$work/in"
  [[ $(cat "$work/in/cluster") == "$SHOAL_CLUSTER" ]] || exit 1
  mkdir -p "$work/out/control" "$work/out/nodes"
  "$cloud" -state "$work/out/control" -registry-import "$work/in/registry"
  install -m 600 "$work/in/admin.token" "$work/out/control/admin.token"
  for node in "$work"/in/nodes/*; do
   name=$(basename "$node")
   [[ $name =~ ^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$ ]] || exit 2
   "$archive" verify "$node"
   "$archive" restore "$node" "$work/out/nodes/$name"
  done
  mv -Tn "$work/out" "$3"
  test ! -e "$work/out"
  ;;
 check) restic check --read-data ;;
 retention-plan) restic forget --dry-run --group-by host,tags --host "$SHOAL_CLUSTER" --tag "$tag" --keep-daily 7 --keep-weekly 5 --keep-monthly 12 ;;
 *) echo 'cold-backup.sh save CONTROL NODE... | restore SNAPSHOT NEW_DIR | check | retention-plan' >&2; exit 2 ;;
esac
