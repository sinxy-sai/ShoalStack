#!/usr/bin/env bash
# Optional public test guest from cnlohr/mini-rv32ima-images, never bundled.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
mkdir -p state/images
tmp=$(mktemp -d "$PWD"/state/.linux-XXXXXX)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
curl --fail --location --silent --show-error --max-time 120 \
  https://raw.githubusercontent.com/cnlohr/mini-rv32ima-images/master/images/linux-6.1.14-rv32nommu-cnl-1.zip -o guest.zip
echo 'add651195348b538c309becb39c5f8ef4f9d15ec275a2954b02016fc38091393  guest.zip' | sha256sum -c -
unzip -p guest.zip Image > Image
echo '5f596134705d5aa8e7c8c406695a560d08faaff4a86bc715659e53cbebba6c7e  Image' | sha256sum -c -
mv Image ../images/linux-6_1.linux
cd ../..
