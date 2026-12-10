# Sourced by formal/check.sh and formal/trace-check.sh: sets jar to tla2tools.jar (release
# v1.7.4) in formal/.cache, downloading it on first use, and exits if its SHA-256 is not the
# expected one.
jar="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/.cache/tla2tools-1.7.4.jar"
if [ ! -f "$jar" ]; then
  mkdir -p "$(dirname "$jar")"
  curl -sSL -o "$jar.part" https://github.com/tlaplus/tlaplus/releases/download/v1.7.4/tla2tools.jar
  mv "$jar.part" "$jar"
fi
if ! echo "936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88  $jar" | sha256sum -c --status; then
  echo "$jar does not have the expected SHA-256; delete it to download it again" >&2
  exit 1
fi
