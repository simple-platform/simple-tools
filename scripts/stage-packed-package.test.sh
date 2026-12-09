#!/usr/bin/env bash
# Tries scripts/stage-packed-package.sh against a stand-in for npm, and checks
# what the stand-in was handed.
#
# THE UPLOAD JOB NEVER RUNS ON A PULL REQUEST. It waits for a release to be
# approved, so a mistake in how the file is handed to npm shows up only during
# a real release, after that version is already public on GitHub. This test is
# where such a mistake is found before the change is merged.
#
# NPM READS A PATH LIKE npm-package/file.tgz AS A GITHUB REPOSITORY NAME. A
# path with one slash and nothing like / or ./ in front looks to npm like
# owner/repository, so it goes looking for a git repository and the upload
# fails. An absolute path is always read as a file. So each case below passes
# the file in a different form, and passes only if npm was handed an absolute
# path to that same file.
#
# THE REAL NPM IS NEVER REACHED. The npm here is a small stand-in that writes
# down what it was asked and uploads nothing. The summary file of the workflow
# is left empty, so a run on GitHub writes nothing into the job's summary.
#
# usage: scripts/stage-packed-package.test.sh

set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
script="$here/stage-packed-package.sh"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
work=$(cd "$work" && pwd -P)

# A tiny packed package: package/package.json with a name and a version.
mkdir -p "$work/build/package" "$work/npm-package" "$work/bin"
echo '{"name":"demo","version":"1.0.0"}' > "$work/build/package/package.json"
tar -czf "$work/npm-package/demo-1.0.0.tgz" -C "$work/build" package

# The stand-in for npm.
cat > "$work/bin/npm" <<'STUB'
#!/usr/bin/env bash
set -eu
state=$(dirname "$0")/state
case "$*" in
  "install --global npm@"*)
    echo "${3#npm@}" > "$state.version" ;;
  "--version")
    cat "$state.version" ;;
  "stage publish "*)
    echo "$3" > "$state.handed" ;;
  *)
    echo "stand-in npm was called with: $*" >&2
    exit 1 ;;
esac
STUB
chmod +x "$work/bin/npm"

expected="$work/npm-package/demo-1.0.0.tgz"

# Each row: the folder to run from, and the argument to pass.
cases=(
  "$work|npm-package/demo-1.0.0.tgz"
  "$work/npm-package|demo-1.0.0.tgz"
  "$work|./npm-package/demo-1.0.0.tgz"
  "$work|$expected"
)

failed=0
for row in "${cases[@]}"; do
  from=${row%%|*}
  arg=${row#*|}
  rm -f "$work/bin/state.handed"

  status=0
  (cd "$from" && PATH="$work/bin:$PATH" GITHUB_STEP_SUMMARY= "$script" "$arg" > "$work/out.txt" 2>&1) || status=$?

  handed=
  if [ -f "$work/bin/state.handed" ]; then
    handed=$(cat "$work/bin/state.handed")
  fi

  if [ "$status" -ne 0 ]; then
    echo "given \"$arg\", the script handed npm \"$handed\": FAILED"
    echo "  The script exited with $status and said: $(cat "$work/out.txt")"
    failed=1
  elif [ "${handed:0:1}" != "/" ]; then
    echo "given \"$arg\", the script handed npm \"$handed\": FAILED"
    echo "  That is not an absolute path. npm reads some relative paths, such as folder/file.tgz, as a GitHub repository name and not as a file, so the script must always hand it an absolute path."
    failed=1
  elif ! [ "$handed" -ef "$expected" ]; then
    echo "given \"$arg\", the script handed npm \"$handed\": FAILED"
    echo "  That is not the file the script was given."
    failed=1
  else
    echo "given \"$arg\", the script handed npm \"$handed\": ok"
  fi
done

exit "$failed"
