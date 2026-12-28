#!/bin/sh
# Usage: scripts/check-fips-module.sh <recorded> <binary|archive.tar.gz>...
#
# Fails unless every binary records GOFIPS140=<recorded> in its build information,
# as `go version -m` prints it: "latest", or a version with its hash (v1.26.0-cd900eea).
# In an archive every file with any execute bit is a binary. POSIX sh: the image builds run it on Alpine.

set -eu

die() {
    printf 'check-fips-module: %s\n' "$*" >&2
    exit 1
}

[ $# -ge 2 ] || die "usage: $0 <recorded> <binary|archive.tar.gz>..."
want="$1"
shift
[ -n "$want" ] || die "the module name is empty"

tmp="$(mktemp -d)"
trap 'rm -rf -- "${tmp:?}"' EXIT
failed=0

# check_binary FILE NAME compares the module FILE records; NAME is what a message calls it.
check_binary() {
    if ! info="$(go version -m "$1" 2>&1)"; then
        printf 'check-fips-module: %s: no Go build information, want GOFIPS140=%s\n' "$2" "$want" >&2
        failed=1
        return 0
    fi
    got="$(printf '%s\n' "$info" | awk -F '\t' '$2 == "build" && index($3, "GOFIPS140=") == 1 { print substr($3, 11) }')"
    if [ "$got" = "$want" ]; then
        printf '%s: GOFIPS140=%s\n' "$2" "$got"
    else
        printf 'check-fips-module: %s: records GOFIPS140=%s, want GOFIPS140=%s\n' "$2" "${got:-(not set)}" "$want" >&2
        failed=1
    fi
}

n=0
for path in "$@"; do
    [ -f "$path" ] || die "$path: no such file"
    case "$path" in
        *.tar.gz)
            n=$((n + 1))
            dir="$tmp/$n"
            mkdir "$dir"
            # -p keeps the modes of the archive whatever the umask.
            tar -xpzf "$path" -C "$dir" || die "$path: cannot be extracted"
            find "$dir" -type f \( -perm -100 -o -perm -010 -o -perm -001 \) >"$tmp/list"
            [ -s "$tmp/list" ] || die "$path: holds no binary"
            while IFS= read -r file; do
                check_binary "$file" "$path: ${file##*/}"
            done <"$tmp/list"
            ;;
        *) check_binary "$path" "$path" ;;
    esac
done

[ "$failed" -eq 0 ] || exit 1
