#!/usr/bin/env bash
# Integration test: bash tests/test-completion.bash
set -euo pipefail
unset CDPATH
project=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

bin="$work/tssh"
comp="$project/completions/tssh.bash"
(cd -- "$project" && GOTOOLCHAIN=local GOWORK=off go build -mod=readonly -o "$bin" .)

export HOME="$work/home with spaces"
unset XDG_DATA_HOME XDG_CONFIG_HOME TABBY_CONFIG_DIRECTORY TSSH_CACHE_TTL
mkdir -p -- "$HOME/.config/tabby"
die() { printf 'Bash completion test: %s\n' "$*" >&2; exit 1; }

cat > "$HOME/.config/tabby/config.yaml" <<'YAML'
profiles:
  - type: ssh
    name: Build server
    options: {host: build.example.test, password: never-emit-this}
  - type: ssh
    name: Team:dev
    options: {host: dev.example.test}
  - type: ssh
    name: -edge
    options: {host: edge.example.test}
YAML
config="$work/alternate config.yaml"
cat > "$config" <<'YAML'
profiles:
  - type: ssh
    name: Alternate host
    options: {host: other.example.test}
YAML

# Source the completion in Bash. The shim enforces the allowlisted
# command line, and detects attempts to invoke either password-related option.
mkdir -- "$work/shim"
cat > "$work/shim/tssh" <<'BASH'
#!/usr/bin/env bash
[[ ! -t 0 ]] || exit 17
if [[ $# == 1 && $1 == --list ]] || [[ $# == 3 && $1 == --config && $3 == --list ]]; then
    exec "$REAL_TSSH" "$@"
fi
printf 'unexpected call\n' >> "$BAD_TSSH_CALLS"
exit 17
BASH
chmod 755 -- "$work/shim/tssh"
export PATH="$work/shim:$PATH" REAL_TSSH="$bin" BAD_TSSH_CALLS="$work/unexpected-calls"
source "$comp"
complete -p tssh >/dev/null
expect_reply() {
    local expected=$1
    shift
    COMP_WORDS=(tssh "$@")
    COMP_CWORD=$((${#COMP_WORDS[@]} - 1))
    _tssh_completion
    [[ ${#COMPREPLY[@]} == 1 && ${COMPREPLY[0]} == "$expected" ]] ||
        die "completion for $*: expected '$expected', got '${COMPREPLY[*]}'"
}
expect_reply '--show-password' '--show'
expect_reply '--pw' '--p'
expect_reply '--pw' 'Build\ server' --p
expect_reply '--pw' Team : dev --p
expect_reply '-v' '-v'
expect_reply '-k' '-k'
expect_reply 'Build\ server' --pw Bu
expect_reply '--skip-saved-password' '--skip-s'
expect_reply 'Build\ server' --show-password Bu
expect_reply 'Build\ server' --skip-saved-password Bu
expect_reply 'dev' --show-password Team : d
expect_reply '-edge' --show-password -- -e
expect_reply 'Alternate\ host' --show-password --config = "\"$config\"" A
expect_reply 'Alternate\ host' --config "\"$config\"" --skip-saved-password A
expect_reply 'Build\ server' --skip-saved-password = true Bu
COMP_WORDS=(tssh --list '')
COMP_CWORD=2
_tssh_completion
[[ ${#COMPREPLY[@]} == 0 && ! -e $BAD_TSSH_CALLS ]]
COMP_WORDS=(tssh -v '')
COMP_CWORD=2
_tssh_completion
[[ ${#COMPREPLY[@]} == 0 && ! -e $BAD_TSSH_CALLS ]]
COMP_WORDS=(tssh -k '')
COMP_CWORD=2
_tssh_completion
[[ ${#COMPREPLY[@]} == 0 && ! -e $BAD_TSSH_CALLS ]]
printf 'Bash completion: OK\n'
