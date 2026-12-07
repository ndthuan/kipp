#!/bin/sh
set -eu

if v=$(git describe --tags --match 'v[0-9]*' --dirty 2>/dev/null); then
	echo "$v"
	exit 0
fi
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
	echo "version.sh: a shallow clone has no commit count; fetch the full history (git fetch --unshallow)" >&2
	exit 1
fi
count=$(git rev-list --count HEAD)
hash=$(git rev-parse --short=12 HEAD)
dirty=
git diff --quiet HEAD -- 2>/dev/null || dirty=-dirty
echo "latest-r$count-$hash$dirty"
