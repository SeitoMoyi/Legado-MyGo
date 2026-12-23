#!/usr/bin/env bash
# Signs CI builds of the Android app with the project's own key, so that a new
# version can be installed over an older one.
#   android-key.sh install      put ANDROID_KEYSTORE_BASE64 where Gradle looks
#   android-key.sh check <dir>  fail unless every APK in <dir> has that key
# Without the secret (forks, pull requests) builds use a temporary key, but a
# release tag fails.
set -euo pipefail

# The public fingerprint of the signing certificate. It must never change.
want=530e6a8ec91ff5b3724272cd1e407202cf80aaf906c014916c9fe6c8e66b91d9
# GitHub's machines set XDG_CONFIG_HOME, and Gradle then looks for the key
# there and not in ~/.android, so the folder is named to later steps.
folder="${ANDROID_USER_HOME:-$HOME/.android}"
key="$folder/debug.keystore"

release() { [[ "${GITHUB_REF:-}" == refs/tags/v* ]]; }

case "${1:-}" in
install)
  if [[ -z "${ANDROID_KEYSTORE_BASE64:-}" ]]; then
    if release; then
      echo "::error::The secret ANDROID_KEYSTORE_BASE64 is missing: a release needs the project's signing key."
      exit 1
    fi
    echo "::warning::No signing key: this APK gets a temporary key and cannot update an installed app."
    exit 0
  fi
  mkdir -p "$folder"
  umask 077
  rm -f "$key"
  base64 -d <<<"$ANDROID_KEYSTORE_BASE64" >"$key"
  got=$(keytool -list -keystore "$key" -storepass android 2>/dev/null | sed -n 's/.*SHA-256): //p' | tr -d ':' | tr 'A-F' 'a-f') || true
  if [[ "$got" != "$want" ]]; then
    echo "::error::ANDROID_KEYSTORE_BASE64 is not the project's signing key (${got:-unreadable})."
    exit 1
  fi
  if [[ -n "${GITHUB_ENV:-}" ]]; then echo "ANDROID_USER_HOME=$folder" >>"$GITHUB_ENV"; fi
  echo "Signing key installed."
  ;;
check)
  signer=$(find "${ANDROID_HOME:?}/build-tools" -name apksigner | sort -V | tail -1)
  mapfile -t apks < <(find "${2:?}" -name '*.apk')
  [[ ${#apks[@]} -gt 0 ]] || { echo "::error::No APK in $2."; exit 1; }
  for apk in "${apks[@]}"; do
    certs=$("$signer" verify --print-certs "$apk")
    got=$(sed -n 's/.*certificate SHA-256 digest: //p' <<<"$certs")
    if [[ "$got" == "$want" ]]; then
      echo "$apk is signed with the project's key."
    elif release || [[ "${HAVE_KEY:-}" == true ]]; then
      echo "::error::$apk is signed with another key (${got:-none})."
      exit 1
    else
      echo "::warning::$apk is signed with a temporary key."
    fi
  done
  ;;
*)
  echo "usage: android-key.sh install | check <dir>" >&2
  exit 2
  ;;
esac
