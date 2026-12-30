#!/usr/bin/env bash
# Start a private host agent. Only ShoalStack listens on TCP (loopback by default).
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
minnow=$(realpath "${MINNOW:-../MinnowVM}")
reef=$(realpath "${REEF:-../ReefVirt}")
mode=${1:-demo}
root="$PWD/state"
if [[ "$mode" == test ]]; then
  root=$(mktemp -d)
fi
agent=
second=
cloud=
cleanup() {
  if [[ -n "$cloud" ]]; then
    kill -TERM "$cloud" 2>/dev/null || true
    wait "$cloud" || true
  fi
  if [[ -n "$second" ]]; then
    kill -TERM "$second" 2>/dev/null || true
    wait "$second" || true
  fi
  if [[ -n "$agent" ]]; then
    kill -TERM "$agent" 2>/dev/null || true
    wait "$agent" || true
  fi
  if [[ "$mode" == test ]]; then rm -rf -- "$root"; fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM
mkdir -p "$root/images"
cp "$minnow/build/harbor.bin" "$root/images/harbor.bin"
if [[ "$mode" == test && -n "${SHOAL_TEST_LINUX:-}" ]]; then
  cp "$PWD/state/images/linux-6_1.linux" "$root/images/"
fi
args=()
if [[ "$mode" == test || -n "${SHOAL_TWO_NODES:-}" ]]; then args+=(-fabric "$root/fabric"); fi
if [[ -n "${TEST_QEMU:-}" ]]; then
  args+=(-qemu "$TEST_QEMU")
  if [[ "$mode" == test ]]; then
    cp "${X86_IMAGES:?}"/debian.{x86,initrd} "$root/images/"
  fi
fi
sock="$root/reef/reef.sock"
"$reef/bin/reefvirtd" -vm "$minnow/build/minnowvm" -images "$root/images" -state "$root/reef" "${args[@]}" &
agent=$!
for _ in {1..100}; do
  kill -0 "$agent"
  if [[ -S "$sock" ]] && "$reef/bin/reefctl" -socket "$sock" list >/dev/null 2>&1; then break; fi
  sleep 0.05
done
kill -0 "$agent"
"$reef/bin/reefctl" -socket "$sock" list >/dev/null
hosts=(-host "reef-01=$sock")
peer="$root/reef2/reef.sock"
if [[ "$mode" == test || -n "${SHOAL_TWO_NODES:-}" ]]; then
  "$reef/bin/reefvirtd" -vm "$minnow/build/minnowvm" -images "$root/images" -state "$root/reef2" "${args[@]}" &
  second=$!
  for _ in {1..100}; do
    kill -0 "$second"
    if [[ -S "$peer" ]] && "$reef/bin/reefctl" -socket "$peer" list >/dev/null 2>&1; then break; fi
    sleep 0.05
  done
  "$reef/bin/reefctl" -socket "$peer" list >/dev/null
  hosts+=(-host "reef-02=$peer")
fi
if [[ "$mode" == test ]]; then
  SHOAL_TEST_PEER="$peer" SHOAL_TEST_SOCKET="$sock" go test -race -count=1 -run '^TestStack' -v .
else
  if [[ -n "${SHOAL_FLOATING_IPS:-}" ]]; then hosts+=(-floating-ips "$SHOAL_FLOATING_IPS"); fi
  ./bin/shoalstack "${hosts[@]}" -state "$root/control" -listen "${LISTEN:-127.0.0.1:3000}" &
  cloud=$!
  wait "$cloud"
fi
