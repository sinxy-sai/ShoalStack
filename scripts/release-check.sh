#!/usr/bin/env bash
# Run on an isolated test host. No existing service or state directory needed.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
export MINNOW="$(realpath "${MINNOW:-../MinnowVM}")"
export REEF="$(realpath "${REEF:-../ReefVirt}")"
export MINNOWVM="$MINNOW/build/minnowvm"
export IMAGES="$MINNOW/build"
export TEST_QEMU="$(command -v "${TEST_QEMU:-qemu-system-x86_64}")"
export X86_IMAGES="$(realpath "${X86_IMAGES:?provide Linux test kernel and initrd directory}")"
test -x "$TEST_QEMU" && test -s "$X86_IMAGES/debian.x86" && test -s "$X86_IMAGES/debian.initrd" || exit 1
for tool in go node npm openssl etcd; do command -v "$tool" >/dev/null; done
tmp=$(mktemp -d /tmp/shoal-check-XXXXXXXX)
trap 'rm -rf -- "$tmp"' EXIT
export REEF_TEST_TLS="$tmp"
(
 cd "$tmp"
 openssl req -newkey ed25519 -nodes -x509 -days 1 -subj /CN=local-integration -keyout ca.key -out ca.pem
 for node in node1 node2; do
   openssl req -newkey ed25519 -nodes -subj "/CN=$node" -keyout "$node.key" -out "$node.csr"
   printf 'subjectAltName=DNS:%s\nextendedKeyUsage=serverAuth,clientAuth\n' "$node" > ext
   openssl x509 -req -in "$node.csr" -CA ca.pem -CAkey ca.key -CAcreateserial -out "$node.pem" -days 1 -extfile ext
   printf '{"name":"%s","listen":"127.0.0.1:0","ca":"%s/ca.pem","cert":"%s/%s.pem","key":"%s/%s.key","clients":["node1","node2"],"peers":{}}\n' "$node" "$tmp" "$tmp" "$node" "$tmp" "$node" > "$node.json"
 done
)
for repo in "$MINNOW" "$REEF" .; do git -C "$repo" log -1 --format='%H %s'; done
make -C "$MINNOW" test
make -C "$REEF" all
(
 cd "$REEF"
 go vet ./...
 go test -race -count=1 -v ./... | tee "$tmp/host.log"
 grep -q '^--- PASS: TestRemoteMigration ' "$tmp/host.log"
 grep -q '^--- PASS: TestHotVolumeAndBackup ' "$tmp/host.log"
 scripts/gateway-test.sh
)
make test recovery quorum
make integration | tee "$tmp/controller.log"
grep -q '^--- PASS: TestStackX86 ' "$tmp/controller.log"
go test -run '^$' -bench '^BenchmarkInventory$' -benchmem -benchtime=1s .
