# Shared reader for the upstream version used by all package formats.
read_project_version() {
    local file=$1 value
    if [[ ! -r $file ]] || ! value=$(<"$file"); then
        printf 'Cannot read project version from %s\n' "$file" >&2
        return 1
    fi
    if [[ ! $value =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
        printf 'Invalid project version in %s (expected MAJOR.MINOR.PATCH)\n' "$file" >&2
        return 1
    fi
    printf '%s\n' "$value"
}
