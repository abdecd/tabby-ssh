#!/usr/bin/env bash
set -euo pipefail

# Run from the repository root. With no base (e.g. a release tag or an
# initial push), check all tracked Go files in the checked-out revision.
base=${1:-}
files=$(mktemp)
trap 'rm -f -- "$files"' EXIT
if [[ -n $base && ! $base =~ ^0+$ ]] && git cat-file -e "$base^{commit}" 2>/dev/null; then
    git diff --name-only --diff-filter=ACMRT -z "$base" HEAD -- '*.go' > "$files"
else
    git ls-files -z -- '*.go' > "$files"
fi
if [[ ! -s $files ]]; then
    printf 'No changed Go files to check.\n'
    exit 0
fi

status=0
while IFS= read -r -d '' file; do
    # Separate invocations keep gopls from mixing diagnostics from different
    # platform views. gopls can print diagnostics even when it exits zero.
    if output=$(gopls check "./$file"); then
        if [[ -n $output ]]; then
            status=1
        fi
    else
        status=1
    fi
    if [[ -n $output ]]; then
        printf '%s\n' "$output"
    fi
done < "$files"
exit "$status"
