#!/usr/bin/env bash
# Refuses a packed npm package of the Simple CLI when its release does not
# hold the programs it was packed for.
#
# THE PACKAGE WORKS WITH ONE SET OF PROGRAMS AND NO OTHER. It holds no
# program. It holds the SHA-256 of each program it was packed beside. When it
# is installed, it downloads the program for the machine from the GitHub
# release of its own version, and runs it only if it matches. A package
# published for other programs than its release holds can be installed by
# nobody, and a version that has been published cannot be replaced.
#
# TWO RUNS CAN BUILD THE SAME VERSION. Every push to `main` computes the
# version its unreleased commits have earned, so two pushes ahead of one
# release each build their own programs, and their own package, under one
# number. The run that is approved first makes the release. The other finds
# the tag and releases nothing, and its package was packed for programs that
# were never released.
#
# So this does what an install will do, for every machine at once: it
# downloads each program the package names from the release the package will
# download from, and checks it against the package's own checksums. The
# address is worked out from the package's version the way the launcher works
# it out (tools/simple-cli/npm/program.js), so no other release can be asked
# by mistake.
#
# usage: check-package-matches-release.sh <file.tgz>
#
# It reads GITHUB_REPOSITORY, which the workflow sets.

set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: check-package-matches-release.sh <file.tgz>" >&2
  exit 2
fi

file=$1
repository=${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is not set, so there is no repository to ask for the release.}
list=simple-cli-checksums.txt

manifest=$(tar -xzOf "$file" package/package.json)
name=$(jq -r '"\(.name)@\(.version)"' <<< "$manifest")
tag="v$(jq -r .version <<< "$manifest")-simple-cli"
release="https://github.com/${repository}/releases/download/${tag}"

folder=$(mktemp -d)
trap 'rm -rf "$folder"' EXIT

# The launcher reads the list whatever its line endings are, so they are made
# plain here before anything else reads it.
if ! tar -xzOf "$file" "package/${list}" 2> /dev/null | tr -d '\r' > "${folder}/${list}"; then
  echo "${file} is ${name}, and it holds no ${list}. Nothing has been published." >&2
  exit 1
fi

# Each line is a checksum and a program's name, which `sha256sum` marks with a
# star when it read the file as binary. The last line is read with or without
# a line ending after it.
count=0
while read -r _ program || [ -n "$program" ]; do
  program=${program#\*}
  if [ -z "$program" ]; then
    continue
  fi

  # The name becomes a file here, so it has to be a plain name.
  if [[ ! "$program" =~ ^[A-Za-z0-9._-]+$ ]]; then
    echo "${file} is ${name}, and its ${list} names \"${program}\", which is not the name of a program. Nothing has been published." >&2
    exit 1
  fi

  # A release that was made a moment ago is asked again before it is given up
  # on.
  if ! curl --fail --silent --show-error --location --retry 3 --retry-all-errors \
    --output "${folder}/${program}" "${release}/${program}"; then
    echo "The release ${tag} did not hand out ${program} (${release}/${program}). ${name} downloads its program from that release, so it is not uploaded without it. Nothing has been published." >&2
    exit 1
  fi

  count=$((count + 1))
done < "${folder}/${list}"

if [ "$count" -eq 0 ]; then
  echo "${file} is ${name}, and its ${list} names no program. Nothing has been published." >&2
  exit 1
fi

if ! (cd "$folder" && sha256sum --check --strict "$list"); then
  echo "${file} is ${name}, and the release ${tag} does not hold the programs it was packed for. If another run made that release, its package is the one to publish. Nothing has been published." >&2
  exit 1
fi

echo "${name}: the release ${tag} holds each of the ${count} programs it was packed for."
